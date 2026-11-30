//go:build !js

package localstate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func Read(name string) ([]byte, error) { return os.ReadFile(name) }

func FileSystem(directory string) (fs.FS, error) { return os.DirFS(directory), nil }

func Write(name string, data []byte) error {
	directory := filepath.Dir(name)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".pencode-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}
