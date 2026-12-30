package peb

import (
	"strings"
	"testing"
)

func TestExtensionLog(t *testing.T) {
	var b strings.Builder
	if err := writeLog(&b, "WARN", "retry\r\nsecond line\n"); err != nil || b.String() != "[WARN] retry\n[WARN] second line\n" {
		t.Fatalf("diagnostic %q: %v", b.String(), err)
	}
	if err := writeLog(&b, "OTHER", "invalid"); err == nil {
		t.Fatal("invalid log level accepted")
	}
}
