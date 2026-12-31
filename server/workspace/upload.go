package workspace

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/pencode-labs/pencode/protocol"
)

// One staged selection per project. Only a complete selection can be published.
type upload struct {
	stage                          *os.Root
	file                           *os.File
	temp, destination              string
	id, remaining                  uint64
	overwrite, started, attachment bool
}

func (p *project) abortUpload() {
	u := p.upload
	if u == nil {
		return
	}
	p.upload = nil
	if u.file != nil {
		u.file.Close()
	}
	u.stage.Close()
	if u.attachment {
		_ = os.RemoveAll(u.temp)
	} else {
		_ = p.root.RemoveAll(filepath.FromSlash(u.temp))
	}
}

func (s *Store) uploadTarget(p *project, name string, overwrite bool) (fs.FileInfo, error) {
	info, err := p.root.Lstat(filepath.FromSlash(name))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if !overwrite && (info != nil || s.occupied(p, name)) {
		return nil, failure(protocol.Conflict, fmt.Sprintf("名称“%s”已存在", path.Base(name)))
	}
	if info != nil && !info.IsDir() && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不能覆盖特殊文件或符号链接：%s", name)
	}
	return info, nil
}

func (s *Store) Upload(d *protocol.Decoder, reply *protocol.Encoder) (err error) {
	if len(d.Buffer) > protocol.UploadChunk {
		return protocol.ErrProtocol
	}
	p, id, flags := s.projects[d.U64()], d.U64(), d.U32()
	if d.Err != nil || id == 0 {
		return protocol.ErrProtocol
	}
	if p == nil {
		return failure(protocol.NotFound, "工作区已关闭")
	}
	if flags == protocol.UploadAbort {
		if p.upload != nil && p.upload.id == id {
			p.abortUpload()
		}
		return d.Done()
	}
	final := flags&protocol.UploadFinal != 0
	flags &^= protocol.UploadFinal
	switch flags {
	case protocol.UploadBegin, protocol.UploadBegin | protocol.UploadOverwrite, protocol.UploadBegin | protocol.UploadAttachment:
		name := d.String()
		if d.Err != nil || !validPath(name) {
			return protocol.ErrProtocol
		}
		if p.upload != nil {
			return failure(protocol.Busy, "请等待当前文件任务完成")
		}
		if flags&protocol.UploadAttachment != 0 {
			if path.Base(name) != name || !filepath.IsLocal(name) {
				return protocol.ErrProtocol
			}
			temp, err := os.MkdirTemp("", "pencode-attachment-*")
			if err != nil {
				return err
			}
			stage, err := os.OpenRoot(temp)
			if err != nil {
				_ = os.Remove(temp)
				return err
			}
			p.upload = &upload{stage: stage, temp: temp, id: id, destination: name, attachment: true}
			break
		}
		overwrite := flags&protocol.UploadOverwrite != 0
		if _, err := s.uploadTarget(p, name, overwrite); err != nil {
			return err
		}
		temp := path.Join(path.Dir(name), SaveTemporaryPrefix+rand.Text())
		if err := p.root.Mkdir(filepath.FromSlash(temp), 0700); err != nil {
			return err
		}
		stage, err := p.root.OpenRoot(filepath.FromSlash(temp))
		if err != nil {
			_ = p.root.Remove(filepath.FromSlash(temp))
			return err
		}
		p.upload = &upload{stage: stage, temp: temp, id: id, destination: name, overwrite: overwrite}
	case 0:
		if p.upload == nil || p.upload.id != id {
			return protocol.ErrProtocol
		}
	default:
		return protocol.ErrProtocol
	}
	defer func() {
		if err != nil || final {
			p.abortUpload()
		}
	}()
	u := p.upload
	if err := u.write(d); err != nil || !final {
		return err
	}
	if !u.started || u.remaining != 0 {
		return protocol.ErrProtocol
	}
	if u.attachment {
		if err := u.stage.Rename("item", u.destination); err != nil {
			return err
		}
		p.attachments = append(p.attachments, u.temp)
		p.upload = nil
		u.stage.Close()
		reply.String(filepath.Join(u.temp, u.destination))
		return nil
	}
	existing, err := s.uploadTarget(p, u.destination, u.overwrite)
	if err != nil {
		return err
	}
	from := path.Join(u.temp, "item")
	if existing != nil {
		info, err := u.stage.Lstat("item")
		if err != nil {
			return err
		}
		if existing.IsDir() || info.IsDir() {
			return copyResource(u.stage, p.root, "item", u.destination, info, make([]byte, 32<<10), 0, true)
		}
	}
	return p.root.Rename(filepath.FromSlash(from), filepath.FromSlash(u.destination))
}

func (u *upload) write(d *protocol.Decoder) error {
	for len(d.Buffer) > 0 {
		if u.remaining == 0 {
			name, mode, size := d.String(), fs.FileMode(d.U32()), d.U64()
			if d.Err != nil || mode & ^(fs.ModeDir|fs.ModePerm) != 0 || mode.IsDir() && size != 0 {
				return protocol.ErrProtocol
			}
			if u.attachment && (u.started || mode.IsDir()) {
				return protocol.ErrProtocol
			}
			if !u.started {
				if name != "" {
					return protocol.ErrProtocol
				}
				u.started = true
			} else if !validPath(name) || strings.Count(name, "/") >= 256 {
				return protocol.ErrProtocol
			}
			target := filepath.FromSlash(path.Join("item", name))
			if mode.IsDir() {
				if err := u.stage.Mkdir(target, mode.Perm()|0700); err != nil {
					return err
				}
				continue
			}
			f, err := u.stage.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
			if err != nil {
				return err
			}
			u.file, u.remaining = f, size
		}
		n := min(u.remaining, uint64(len(d.Buffer)))
		if _, err := u.file.Write(d.Buffer[:n]); err != nil {
			return err
		}
		d.Buffer = d.Buffer[n:]
		u.remaining -= n
		if u.remaining == 0 {
			err := u.file.Close()
			u.file = nil
			if err != nil {
				return err
			}
		}
	}
	return nil
}
