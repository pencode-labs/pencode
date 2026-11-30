package connection

import (
	"bytes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/internal/secrets"
)

const (
	vaultVersion = "v1:"
	vaultPurpose = "pencode browser remote connections v1"
	vaultRounds  = 600_000
)

type ProfileVault struct {
	cipher cipher.AEAD
	saved  []byte
	salt   [16]byte
}

func UnlockProfiles(data []byte, passphrase string) (*ProfileVault, []Profile, error) {
	if passphrase == "" {
		return nil, nil, errors.New("请输入连接口令")
	}
	vault := &ProfileVault{saved: data}
	var payload []byte
	if len(data) == 0 {
		rand.Read(vault.salt[:])
	} else {
		if len(data) < len(vaultVersion) || len(data) > base64.RawStdEncoding.EncodedLen(profilesLimit+64)+len(vaultVersion) ||
			string(data[:len(vaultVersion)]) != vaultVersion {
			return nil, nil, errors.New("invalid encrypted connection storage")
		}
		var err error
		payload, err = base64.RawStdEncoding.DecodeString(string(data[len(vaultVersion):]))
		if err != nil || len(payload) <= len(vault.salt) {
			return nil, nil, errors.New("invalid encrypted connection storage")
		}
		copy(vault.salt[:], payload)
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, vault.salt[:], vaultRounds, secrets.KeySize)
	if err != nil {
		return nil, nil, err
	}
	vault.cipher, err = secrets.NewCipher(key)
	clear(key)
	if err != nil || len(payload) == 0 {
		return vault, nil, err
	}
	plain, err := vault.cipher.Open(nil, nil, payload[len(vault.salt):], []byte(vaultPurpose))
	if err != nil {
		return nil, nil, errors.New("连接口令有误，或加密配置已损坏")
	}
	defer clear(plain)
	var stored []profileJSON
	if err := json.Unmarshal(plain, &stored); err != nil {
		return nil, nil, errors.New("invalid encrypted connection storage")
	}
	profiles := make([]Profile, len(stored))
	for i, profile := range stored {
		profiles[i] = Profile(profile)
	}
	return vault, profiles, nil
}

func (v *ProfileVault) Save(name string, profiles []Profile) error {
	current, err := localstate.Read(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !bytes.Equal(current, v.saved) {
		return errors.New("其他页面已更改连接配置，请刷新后再保存")
	}
	stored := make([]profileJSON, len(profiles))
	for i, profile := range profiles {
		stored[i] = profileJSON(profile)
	}
	plain, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	defer clear(plain)
	if len(plain) > profilesLimit {
		return fmt.Errorf("连接配置超过 64 KiB 预算")
	}
	payload := v.cipher.Seal(append([]byte(nil), v.salt[:]...), nil, plain, []byte(vaultPurpose))
	data := base64.RawStdEncoding.AppendEncode([]byte(vaultVersion), payload)
	if err := localstate.Write(name, data); err != nil {
		return err
	}
	v.saved = data
	return nil
}
