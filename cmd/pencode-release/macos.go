package main

import (
	"fmt"
	"os/exec"
	"path/filepath"

	"github.com/pencode-labs/pencode/internal/updater"
)

// Editor inputs never request one-time codes. Opt out before distributing the
// bundle so macOS doesn't launch its AutoFill helper for ordinary text input.
func configureMacOSBundle(bundle, version string) error {
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	for _, command := range []*exec.Cmd{
		exec.Command("/usr/bin/plutil", "-replace", "NSAutoFillRequiresTextContentTypeForOneTimeCodeOnMac", "-bool", "true", plist),
		exec.Command("/usr/bin/plutil", "-replace", "CFBundleVersion", "-string", version, plist),
		exec.Command("/usr/bin/plutil", "-replace", "CFBundleShortVersionString", "-string", version, plist),
		exec.Command("/usr/bin/plutil", "-replace", "CFBundleDocumentTypes", "-xml", macOSDocumentTypes(), plist),
		// Sign nested code before replacing the bundle signature produced by Onix.
		exec.Command("/usr/bin/codesign", "--force", "--sign", "-", filepath.Join(bundle, "Contents", "MacOS", updater.HelperName())),
		exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundle),
	} {
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("configure macOS bundle: %s: %w: %s", command.Path, err, output)
		}
	}
	return nil
}
