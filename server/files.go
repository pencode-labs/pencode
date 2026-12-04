package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pencode-labs/pencode/internal/buffer"
	"github.com/pencode-labs/pencode/protocol"
	"github.com/pencode-labs/pencode/server/workspace"
)

func appendServiceFile(dst []byte, root, name string, links bool, limit int) ([]byte, error) {
	if !filepath.IsLocal(name) {
		return nil, protocol.ErrProtocol
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	info, err := r.Lstat(name)
	if links && os.IsNotExist(err) {
		return dst, nil
	}
	if err != nil {
		return nil, err
	}
	if links && info.Mode()&os.ModeSymlink != 0 {
		v, err := r.Readlink(name)
		return append(dst, v...), err
	}
	if links && (!info.Mode().IsRegular() || info.Size() > int64(limit)) {
		return nil, errors.New("file exceeds read budget")
	}
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, errors.New("file exceeds read budget")
	}
	data, err := buffer.AppendReadAll(dst, f, int(info.Size()), limit)
	if errors.Is(err, buffer.ErrLimit) {
		return nil, errors.New("file exceeds read budget")
	}
	return data, err
}
func (s *services) saveServiceFile(root, name, before, after string) error {
	if !filepath.IsLocal(name) {
		return protocol.ErrProtocol
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	info, err := r.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	mode := os.FileMode(0644)
	if info != nil {
		if !info.Mode().IsRegular() {
			return errors.New("result must be a regular file")
		}
		mode = info.Mode().Perm()
	}
	data, err := appendServiceFile(nil, root, name, true, protocol.MaxMessage-4096)
	if err != nil {
		return err
	}
	if string(data) != before {
		return errors.New("文件已被外部修改，请重新打开差异文件。")
	}
	var tmp string
	var f *os.File
	for n := 0; n < 8; n++ {
		tmp = filepath.Join(filepath.Dir(name), fmt.Sprintf("%s%d-%d", workspace.SaveTemporaryPrefix, time.Now().UnixNano(), n))
		f, err = r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	err = f.Chmod(mode)
	if err == nil {
		_, err = f.WriteString(after)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := r.Rename(tmp, name); err != nil {
		return err
	}
	s.history.Saved(r, filepath.ToSlash(name), int64(len(after)), nil)
	return nil
}

func (s *services) file(op protocol.Operation, root string, d *protocol.Decoder, e *protocol.Encoder) error {
	switch op {
	case protocol.FileRead:
		name, flags, limit := d.String(), d.U32(), int(d.U32())
		if flags > 1 || limit <= 0 || limit > protocol.MaxMessage-4096 {
			return protocol.ErrProtocol
		}
		if err := d.Done(); err != nil {
			return err
		}
		header := len(e.Buffer)
		e.U32(0)
		data, err := appendServiceFile(e.Buffer, root, name, flags != 0, limit)
		if err != nil {
			return err
		}
		binary.LittleEndian.PutUint32(data[header:], uint32(len(data)-header-4))
		e.Buffer = data
	case protocol.FileSave:
		name, before, after := d.String(), d.String(), d.String()
		if err := d.Done(); err != nil {
			return err
		}
		return s.saveServiceFile(root, name, before, after)
	}
	return nil
}

func (s *services) fileHistory(ctx context.Context, op protocol.Operation, root string, d *protocol.Decoder, e *protocol.Encoder) error {
	name := d.String()
	if op != protocol.FileHistoryList {
		v := protocol.FileVersion{Path: name, Time: d.U64()}
		if err := d.Done(); err != nil {
			return err
		}
		if op == protocol.FileHistoryRead {
			data, err := workspace.ReadFileHistory(root, v)
			if err == nil {
				e.Bytes(data)
			}
			return err
		}
		r, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer r.Close()
		return s.history.Restore(r, v)
	}
	recursive := d.U32()
	before := protocol.FileVersion{Path: d.String(), Time: d.U64()}
	if err := d.Done(); err != nil || recursive > 1 {
		return protocol.ErrProtocol
	}
	page, more, err := s.history.List(ctx, root, name, recursive != 0, before)
	if err != nil {
		return err
	}
	e.U32(boolNumber(more))
	e.U32(uint32(len(page)))
	for _, v := range page {
		e.String(v.Path)
		e.U64(v.Time)
	}
	return nil
}
