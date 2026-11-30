//go:build !windows

package extensionhost

import "os"

func moveInstalledPackage(target, backup string) error {
	return os.Rename(target, backup)
}
