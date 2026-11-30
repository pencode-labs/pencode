package extensionhost

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func moveInstalledPackage(target, backup string) error {
	err := os.Rename(target, backup)
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	// Each window has its own backend. A native extension from another window
	// can still hold the directory after the updating backend stops its peers.
	installed, inspectErr := Inspect(filepath.Dir(target), filepath.Base(target))
	if inspectErr != nil || installed.JavaScript() {
		return err
	}
	if stopErr := stopPackageExecutable(filepath.Join(target, filepath.FromSlash(installed.Entry))); stopErr != nil {
		return errors.Join(err, stopErr)
	}
	return os.Rename(target, backup)
}

func stopPackageExecutable(executable string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	name := filepath.Base(executable)
	var image [32768]uint16
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			continue
		}
		process, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, entry.ProcessID)
		if openErr != nil {
			continue
		}
		size := uint32(len(image))
		match := windows.QueryFullProcessImageName(process, 0, &image[0], &size) == nil &&
			strings.EqualFold(windows.UTF16ToString(image[:size]), executable)
		var stopErr error
		if match {
			stopErr = stopPackageProcess(process)
		}
		windows.CloseHandle(process)
		if stopErr != nil {
			return fmt.Errorf("stop extension process %d: %w", entry.ProcessID, stopErr)
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return err
}

func stopPackageProcess(process windows.Handle) error {
	// TerminateProcess is asynchronous, and returns access denied if the process
	// has already exited. Wait on the same handle in either case.
	if err := windows.TerminateProcess(process, 1); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	state, err := windows.WaitForSingleObject(process, 5000)
	if err != nil {
		return err
	}
	if state != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("timed out waiting for the extension process to exit")
	}
	return nil
}
