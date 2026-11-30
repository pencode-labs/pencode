package windowstate

import (
	"errors"
	"os"
)

var errLocked = errors.New("window state is locked")

func lock(string, bool) (*os.File, error) { return nil, errors.ErrUnsupported }

func desktopForeground(*os.File, bool) {}
