package secrets

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const desktopVersion = "v1:"

func SealDesktop(value, purpose string) (string, error) {
	if value == "" {
		return "", nil
	}
	aead, err := desktopCipher(true)
	if err != nil {
		return "", err
	}
	data := aead.Seal(nil, nil, []byte(value), []byte(purpose))
	return desktopVersion + base64.RawStdEncoding.EncodeToString(data), nil
}

func OpenDesktop(value, purpose string) (string, error) {
	if value == "" {
		return "", nil
	}
	if len(value) < len(desktopVersion) || value[:len(desktopVersion)] != desktopVersion {
		return "", errors.New("unsupported credential encryption format")
	}
	data, err := base64.RawStdEncoding.DecodeString(value[len(desktopVersion):])
	if err != nil {
		return "", errors.New("invalid encrypted credential")
	}
	aead, err := desktopCipher(false)
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, nil, data, []byte(purpose))
	return string(plain), err
}

func desktopCipher(create bool) (cipher.AEAD, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(config, "pencode", "credentials")
	name := filepath.Join(directory, "key")
	key, err := readDesktopKey(name)
	if create && errors.Is(err, os.ErrNotExist) {
		if err := createDesktopKey(directory, name); err != nil {
			return nil, err
		}
		key, err = readDesktopKey(name)
	}
	if err != nil {
		return nil, fmt.Errorf("read desktop credential key: %w", err)
	}
	defer clear(key)
	return NewCipher(key)
}

func readDesktopKey(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != KeySize ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("invalid desktop credential key or file permissions")
	}
	return os.ReadFile(name)
}

func createDesktopKey(directory, name string) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".key-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	var key [KeySize]byte
	rand.Read(key[:])
	_, err = file.Write(key[:])
	clear(key[:])
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	// Publish the complete key without replacing one created by another process.
	if err := os.Link(file.Name(), name); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
