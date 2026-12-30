package peb

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/pencode-labs/pencode/output"
)

// Log writes one diagnostic to extension stderr. The host supplies the clock
// and extension identity. Every physical line carries its own severity.
func Log(level output.Level, message string) error {
	return writeLog(os.Stderr, level, message)
}

func writeLog(w io.Writer, level output.Level, message string) error {
	switch level {
	case output.Debug, output.Info, output.Warn, output.Error:
	default:
		return fmt.Errorf("invalid output level %q", level)
	}
	message = strings.TrimSuffix(strings.TrimSuffix(message, "\n"), "\r")
	message = strings.ReplaceAll(message, "\r\n", "\n")
	prefix := "[" + string(level) + "] "
	_, err := io.WriteString(w, prefix+strings.ReplaceAll(message, "\n", "\n"+prefix)+"\n")
	return err
}
