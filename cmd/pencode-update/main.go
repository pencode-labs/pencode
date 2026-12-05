//go:build !js

// pencode-update runs independently of the desktop application's resource loader.
package main

import (
	"fmt"
	"os"

	"github.com/pencode-labs/pencode/internal/updater"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: pencode-update install.json")
		os.Exit(2)
	}
	if err := updater.RunHelper(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
