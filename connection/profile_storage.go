package connection

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/internal/secrets"
)

type profileJSON Profile

type storedProfile struct {
	WebSocketToken string `json:"websocketTokenEncrypted,omitempty"`
	TCPToken       string `json:"tcpTokenEncrypted,omitempty"`
	profileJSON
}

func (p Profile) WithoutTokens() Profile {
	p.WebSocket.Token, p.TCP.Token = "", ""
	return p
}

func (p Profile) MarshalJSON() ([]byte, error) {
	webSocket, err := secrets.SealDesktop(p.WebSocket.Token, "profile websocket "+p.WebSocket.Address)
	if err != nil {
		return nil, err
	}
	tcp, err := secrets.SealDesktop(p.TCP.Token, "profile tcp "+p.TCP.Address)
	if err != nil {
		return nil, err
	}
	return json.Marshal(storedProfile{WebSocketToken: webSocket, TCPToken: tcp, profileJSON: profileJSON(p.WithoutTokens())})
}

func (p *Profile) UnmarshalJSON(data []byte) error {
	var saved storedProfile
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if saved.WebSocketToken != "" {
		token, err := secrets.OpenDesktop(saved.WebSocketToken, "profile websocket "+saved.WebSocket.Address)
		if err != nil {
			return err
		}
		saved.WebSocket.Token = token
	}
	if saved.TCPToken != "" {
		token, err := secrets.OpenDesktop(saved.TCPToken, "profile tcp "+saved.TCP.Address)
		if err != nil {
			return err
		}
		saved.TCP.Token = token
	}
	*p = Profile(saved.profileJSON)
	return nil
}

// HasLegacyToken detects the plaintext field emitted by previous JSON writers.
func HasLegacyToken(data []byte) bool { return bytes.Contains(data, []byte("\"token\":")) }

const (
	profilesLimit          = 64 << 10
	encryptedProfilesLimit = 128 << 10
)

func ProfilePath() string {
	if runtime.GOOS == "js" {
		return "connections"
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(directory, "pencode", "resources", "connection.json")
}

func LoadProfiles(name string) []Profile {
	profiles, _ := ReadProfiles(name)
	return profiles
}

func ReadProfiles(name string) ([]Profile, error) {
	if name == "" {
		return nil, nil
	}
	file, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, encryptedProfilesLimit+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	if len(data) > encryptedProfilesLimit {
		return nil, fmt.Errorf("连接配置超过 64 KiB 预算")
	}
	var profiles Profiles
	if err := json.Unmarshal(data, &profiles); err != nil {
		return nil, err
	}
	if HasLegacyToken(data) {
		if len(data) > profilesLimit {
			return nil, fmt.Errorf("连接配置超过 64 KiB 预算")
		}
		return profiles.Connections, SaveProfiles(name, profiles.Connections)
	}
	return profiles.Connections, nil
}

func SaveProfiles(name string, profiles []Profile) error {
	if name == "" {
		return nil
	}
	data, err := json.MarshalIndent(Profiles{Connections: profiles}, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > profilesLimit {
		stored := struct {
			Connections []profileJSON `json:"connections"`
		}{Connections: make([]profileJSON, len(profiles))}
		for i, profile := range profiles {
			stored.Connections[i] = profileJSON(profile)
		}
		plain, err := json.MarshalIndent(stored, "", "  ")
		defer clear(plain)
		if err != nil {
			return err
		}
		if len(plain) > profilesLimit || len(data) > encryptedProfilesLimit {
			return fmt.Errorf("连接配置超过 64 KiB 预算")
		}
	}
	return localstate.Write(name, data)
}
