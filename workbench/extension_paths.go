package workbench

import (
	"context"
	"strings"

	"github.com/pencode-labs/pencode/peb"
)

type extensionPathSearch struct {
	worker          *latestWorker[pencodeQuickJob, pencodeQuickResult]
	cancel          context.CancelFunc
	ref, query      string
	index, revision uint64
	submitted       bool
}

func (s *pencodeExtensionSurface) setPathSearch(ref, query string) {
	search := s.pathSearch
	if ref == "" {
		if search != nil {
			search.cancel()
			search.worker.close()
			s.pathSearch = nil
		}
		return
	}
	if search == nil {
		search = &extensionPathSearch{}
		search.worker, search.cancel = s.model.newPathSearchWorker(false)
		s.pathSearch = search
	}
	if search.ref != ref || search.query != query {
		search.ref, search.query, search.submitted = ref, query, false
	}
}

func (s *pencodeExtensionSurface) pollPathSearch() {
	search, project := s.pathSearch, s.project
	if search == nil {
		return
	}
	var index uint64
	if project != nil && project.backend != nil {
		index = project.index
	}
	if !search.submitted || search.index != index {
		search.index, search.submitted = index, true
		search.revision++
		if index == 0 {
			s.send(peb.EditorEvent{Kind: "pathsearch", Ref: search.ref, Value: search.query}, "项目索引尚未就绪")
			return
		}
		search.worker.submit(s.model.pathSearchJob(project, search.query, search.revision))
	}
	search.worker.poll(func(result *pencodeQuickResult) {
		if result.job.revision != search.revision {
			return
		}
		event := peb.EditorEvent{Kind: "pathsearch", Ref: search.ref, Value: search.query}
		if result.err != nil {
			s.send(event, result.err.Error())
			return
		}
		// NUL is unambiguous even for filenames containing newlines.
		event.Data = strings.Join(result.paths[:min(len(result.paths), len(pencodeQuickRowRefs))], "\x00")
		s.send(event, "")
	})
}
