package workbench

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/pencode-labs/pencode/protocol"
	"github.com/pencode-labs/pencode/textsearch"
)

type folderFileDetails struct {
	err     error
	matches []protocol.TextMatch
}

type folderPageDetails struct {
	cancel context.CancelFunc
	ready  <-chan [folderSearchPageSize]folderFileDetails
	files  [folderSearchPageSize]folderFileDetails
}

func (d *folderPageDetails) reset() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = folderPageDetails{}
}

// The initial result carries every matching file and a global preview budget.
// Reconstruct missing previews only for the current page, from the same content.
func (m *workspaceModel) loadFolderSearchPage() {
	s := &m.folderSearch
	if !s.result.Truncated {
		return
	}
	type source struct {
		path, digest, content string
		slot                  int
		open                  bool
	}
	var sources []source
	first := s.page * folderSearchPageSize
	for i := first; i < min(first+folderSearchPageSize, len(s.result.Files)); i++ {
		file := &s.result.Files[i]
		if len(file.Matches) >= min(file.Count, protocol.TextSearchLimit) {
			continue
		}
		src := source{path: file.Path, digest: file.Digest, slot: i - first}
		if f := s.project.Files[file.Path]; f != nil && f.text() {
			src.content, src.open = f.content(), true
		}
		sources = append(sources, src)
	}
	if len(sources) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	ready := make(chan [folderSearchPageSize]folderFileDetails, 1)
	s.details.cancel, s.details.ready = cancel, ready
	root, backend, query, options, wake := s.project.Path, m.backend, s.query, s.options, m.backgroundWake()
	go func() {
		defer cancel()
		var result [folderSearchPageSize]folderFileDetails
		pattern, compileErr := textsearch.Compile(query, options)
		var scratch []textsearch.Match
		for _, src := range sources {
			if ctx.Err() == context.Canceled {
				return
			}
			var content []byte
			err := compileErr
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				if src.open {
					content = []byte(src.content)
				} else {
					content, err = backend.ReadFile(ctx, root, src.path)
				}
			}
			if err == nil {
				sum := sha256.Sum256(content)
				if string(sum[:]) != src.digest {
					err = errors.New("文件已改变，请重新搜索")
				}
			}
			if err == nil {
				scratch = pattern.FindAll(content, scratch, protocol.TextSearchLimit)
				var file protocol.SearchFile
				file.SetPreviews(content, scratch)
				result[src.slot].matches = file.Matches
			}
			result[src.slot].err = err
		}
		ready <- result
		if wake != nil {
			wake()
		}
	}()
}

func (m *workspaceModel) pollFolderPageDetails() bool {
	s := &m.folderSearch
	select {
	case files := <-s.details.ready:
		selected := s.rows[s.index]
		s.details.files, s.details.ready, s.details.cancel = files, nil, nil
		s.rebuildPage(selected)
		return true
	default:
		return false
	}
}
