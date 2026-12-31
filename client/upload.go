package client

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pencode-labs/pencode/internal/buffer"
	"github.com/pencode-labs/pencode/protocol"
)

// Upload batches small entries and streams large files across bounded requests.
type Upload struct {
	ctx        context.Context
	client     *Client
	attachment *string
	data       protocol.Encoder
	sent       bool
}

// Upload copies one local resource. A browser supplies a writer for its File
// objects. Only the destination and paths relative to the selection go on wire.
func (c *Client) Upload(ctx context.Context, target uint64, source, directory string, overwrite bool, write func(*Upload) error) (err error) {
	flags := protocol.UploadBegin
	if overwrite {
		flags |= protocol.UploadOverwrite
	}
	return c.upload(ctx, target, source, directory, flags, write, nil)
}

// UploadAttachment keeps a single file outside the project until the workspace closes.
func (c *Client) UploadAttachment(ctx context.Context, target uint64, source string, write func(*Upload) error) (string, error) {
	var name string
	err := c.upload(ctx, target, source, "", protocol.UploadBegin|protocol.UploadAttachment, write, &name)
	return name, err
}

func (c *Client) upload(ctx context.Context, target uint64, source, directory string, flags uint32, write func(*Upload) error, attachment *string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	name := filepath.Base(source)
	if len(directory)+len(name)+25 > protocol.UploadChunk || name == "." || name == ".." || name == "" || strings.ContainsAny(name, "/\\\x00") {
		return protocol.ErrProtocol
	}
	c.mu.Lock()
	c.next++
	id := c.next
	c.mu.Unlock()
	b := buffer.Get(protocol.UploadChunk)
	defer buffer.Put(b)
	u := Upload{ctx: ctx, client: c, attachment: attachment, data: protocol.Encoder{Buffer: b.Bytes[:0]}}
	u.data.U64(target)
	u.data.U64(id)
	u.data.U32(flags)
	u.data.String(path.Join(directory, name))
	defer func() {
		if err != nil && u.sent {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			binary.LittleEndian.PutUint32(u.data.Buffer[16:], protocol.UploadAbort)
			_, _ = c.request(cleanup, protocol.ResourceUpload, u.data.Buffer[:20])
		}
	}()
	if write != nil {
		err = write(&u)
	} else {
		err = u.local(source)
	}
	if err != nil {
		return err
	}
	return u.flush(true)
}

func (u *Upload) flush(final bool) error {
	if final {
		u.data.Buffer[16] |= byte(protocol.UploadFinal)
	}
	u.sent = true
	ctx, cancel := context.WithTimeout(u.ctx, 30*time.Second)
	defer cancel()
	reply, err := u.client.request(ctx, protocol.ResourceUpload, u.data.Buffer)
	if err == nil && final && u.attachment != nil {
		d := protocol.Decoder{Buffer: reply}
		*u.attachment = d.String()
		err = d.Done()
	}
	u.data.Buffer = u.data.Buffer[:16]
	u.data.U32(0)
	return err
}

func (u *Upload) local(source string) error {
	if !filepath.IsAbs(source) {
		return protocol.ErrProtocol
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return u.addFile(nil, source, info)
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return u.Add("", info.Mode(), 0, nil)
		}
		child, err := entry.Info()
		if err != nil {
			return err
		}
		if child.IsDir() {
			return u.Add(name, child.Mode(), 0, nil)
		}
		return u.addFile(root, name, child)
	})
}

func (u *Upload) addFile(root *os.Root, name string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("只能复制普通文件或文件夹：%s", name)
	}
	var f *os.File
	var err error
	if root == nil {
		f, err = os.Open(name)
		name = ""
	} else {
		f, err = root.Open(filepath.FromSlash(name))
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return u.Add(name, info.Mode(), info.Size(), f)
}

// Add writes the root (empty name) followed by descendants in parent-first order.
func (u *Upload) Add(name string, mode fs.FileMode, size int64, r io.Reader) error {
	if err := u.ctx.Err(); err != nil {
		return err
	}
	if u.attachment != nil && (name != "" || mode.IsDir()) {
		return fmt.Errorf("请选择普通文件")
	}
	if size < 0 || size > 0 && (r == nil || mode.IsDir()) || len(name)+16 > protocol.UploadChunk-20 || strings.Count(name, "/") >= 256 {
		return protocol.ErrProtocol
	}
	if len(u.data.Buffer)+16+len(name) > protocol.UploadChunk {
		if err := u.flush(false); err != nil {
			return err
		}
	}
	u.data.String(name)
	u.data.U32(uint32(mode & (fs.ModeDir | fs.ModePerm)))
	u.data.U64(uint64(size))
	for size > 0 {
		if len(u.data.Buffer) == protocol.UploadChunk {
			if err := u.flush(false); err != nil {
				return err
			}
		}
		n := min(size, int64(protocol.UploadChunk-len(u.data.Buffer)))
		start := len(u.data.Buffer)
		u.data.Buffer = u.data.Buffer[:start+int(n)]
		if _, err := io.ReadFull(r, u.data.Buffer[start:]); err != nil {
			return err
		}
		size -= n
	}
	return nil
}
