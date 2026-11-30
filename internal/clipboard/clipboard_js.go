package clipboard

import (
	"context"
	"errors"
)

func HasFiles() bool { return false }

func ReadFiles(context.Context) ([]string, error) { return nil, errors.ErrUnsupported }

func ReadImage(context.Context) ([]byte, error) { return nil, errors.ErrUnsupported }
