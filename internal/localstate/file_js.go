package localstate

import (
	"io/fs"
	"sync"

	onixfs "github.com/onix-engine/onix/fs"
)

var browserFileSystem = sync.OnceValues(func() (*onixfs.FileSystem, error) {
	return onixfs.New("pencode")
})

func FileSystem(string) (fs.FS, error) {
	return browserFileSystem()
}

func Read(name string) ([]byte, error) {
	files, err := browserFileSystem()
	if err != nil {
		return nil, err
	}
	return files.ReadFile(name)
}

func Write(name string, data []byte) error {
	files, err := browserFileSystem()
	if err != nil {
		return err
	}
	return files.WriteFile(name, data)
}
