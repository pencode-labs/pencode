package workbench

import (
	"context"
	"errors"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/text"
	"github.com/onix-engine/onix/text/piecetree"
	"github.com/pencode-labs/pencode/client"
)

const gitAnnotationRef = "editor-context-git-annotate"
const gitAnnotationPadding = 6

type gitAnnotation struct {
	label, detail string
	color         uint8
}

type gitAnnotationQuery struct {
	backend        *client.Client
	project        *pencodeProject
	file           *openFile
	source         piecetree.Snapshot
	root, relative string
}

type gitAnnotationJob struct {
	ctx context.Context
	gitAnnotationQuery
	serial uint64
}

type gitAnnotationResult struct {
	err     error
	commits []gitAnnotation
	lines   []uint32
	serial  uint64
}

type pencodeGitAnnotations struct {
	cancel  context.CancelFunc
	worker  *latestWorker[gitAnnotationJob, gitAnnotationResult]
	due     time.Time
	status  gitAnnotation
	query   gitAnnotationQuery
	result  gitAnnotationResult
	metrics gitAnnotationMetrics
	paint   gitAnnotationPaint
	serial  uint64
	reload  bool
}

type gitAnnotationMetrics struct {
	font      *text.Font
	size, dpi float64
	serial    uint64
}

func gitAnnotatable(project *pencodeProject, file *openFile) bool {
	if project == nil || file == nil || file.page.Paged || file.untitled() {
		return false
	}
	name := file.Path
	return name != "" && name != "." && name != ".." && !strings.HasPrefix(name, "../") &&
		!path.IsAbs(name) && !(len(name) >= 2 && name[1] == ':')
}

func (m *workspaceModel) gitAnnotationWidth() int {
	if file := m.activeFile(); file != nil && file.gitAnnotated && m.textEditorActive() && m.actions.ui.editor == nil && gitAnnotatable(m.activeProjectState(), file) {
		if file.gitAnnotationWidth != 0 {
			return file.gitAnnotationWidth
		}
		return 8*m.settings.FontSize + 2*gitAnnotationPadding
	}
	return 0
}

// Measure once per result and font. Every viewport of the file uses the same width.
func (a *pencodeGitAnnotations) fitWidth(value *scene.Text2D, limit int) bool {
	if a.result.serial == 0 || value.Font == nil {
		return false
	}
	metrics := gitAnnotationMetrics{value.Font, value.FontSize, value.DPI, a.result.serial}
	if metrics == a.metrics {
		return false
	}
	width, _, _ := scene.MeasureTextValue2D(value, a.status.label)
	for _, commit := range a.result.commits {
		w, _, _ := scene.MeasureTextValue2D(value, commit.label)
		width = max(width, w)
		if width >= float32(limit-2*gitAnnotationPadding) {
			break
		}
	}
	a.metrics = metrics
	pixels := min(limit, int(math.Ceil(float64(width)))+2*gitAnnotationPadding)
	file := a.query.file
	changed := file.gitAnnotationWidth != pixels
	file.gitAnnotationWidth = pixels
	return changed
}

func (a *pencodeGitAnnotations) stop() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

func (m *workspaceModel) updateGitAnnotations(width int) {
	a := m.editor.git
	if width == 0 {
		if a == nil || a.query.file == nil {
			return
		}
		a.stop()
		a.query, a.result = gitAnnotationQuery{}, gitAnnotationResult{}
		a.status = gitAnnotation{}
		return
	}
	if a == nil {
		a = &pencodeGitAnnotations{worker: newLatestWorker(runGitAnnotation, func(r *gitAnnotationResult) { *r = gitAnnotationResult{} }, nil, m.backgroundWake())}
		m.editor.git = a
	}
	if !m.backendConnected() {
		a.stop()
		a.query, a.result = gitAnnotationQuery{}, gitAnnotationResult{}
		a.status = gitAnnotation{label: m.tr("工作区服务未连接，请等待连接恢复")}
		return
	}
	file, project := m.activeFile(), m.activeProjectState()
	query := gitAnnotationQuery{backend: m.backend, project: project, file: file, source: file.snapshot(), root: project.Path, relative: file.Path}
	if a.query != query || a.reload {
		a.stop()
		now := time.Now()
		a.due = now
		if a.query.file == file {
			a.due = now.Add(180 * time.Millisecond)
		}
		a.query, a.result, a.reload = query, gitAnnotationResult{}, false
		a.serial++
		a.status = gitAnnotation{label: m.tr("正在加载…")}
	}
	if a.result.serial == a.serial {
		return
	}
	if a.cancel == nil {
		if time.Now().Before(a.due) && m.app != nil && m.app.WakeAt != nil {
			m.app.WakeAt(a.due)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		a.cancel = cancel
		a.worker.submit(gitAnnotationJob{ctx: ctx, gitAnnotationQuery: query, serial: a.serial})
	}
	a.worker.poll(func(result *gitAnnotationResult) {
		if result.serial != a.serial {
			return
		}
		a.stop()
		a.result, a.status = *result, gitAnnotation{}
		if result.err != nil {
			a.status = gitAnnotation{label: m.tr("无法显示 Git 注释"), detail: result.err.Error()}
		} else {
			label := m.tr("未提交")
			a.result.commits[1] = gitAnnotation{label: label, detail: label, color: sourceGraphColorCount}
		}
	})
}

func runGitAnnotation(job gitAnnotationJob, result *gitAnnotationResult) bool {
	result.serial = job.serial
	data, err := job.backend.GitBlame(job.ctx, job.root, job.relative, job.source)
	if err != nil {
		result.err = err
		return true
	}
	count := job.source.Lines()
	if end := job.source.Len(); end == 0 || job.source.ByteAt(end-1) == '\n' {
		count--
	}
	result.lines, result.commits, result.err = parseGitAnnotation(string(data), count)
	return true
}

func parseGitAnnotation(data string, lineCount int) ([]uint32, []gitAnnotation, error) {
	lines := make([]uint32, lineCount)
	// Zero is an empty visual row. One denotes a working-tree line.
	commits := []gitAnnotation{{}, {}}
	if len(data) == 0 {
		for i := range lines {
			lines[i] = 1
		}
		return lines, commits, nil
	}
	invalid := errors.New("invalid Git blame output")
	ids := make(map[string]uint32)
	var hash, author, seconds, subject string
	var start, count, total int
	for line := range strings.SplitSeq(data, "\n") {
		if line == "" {
			continue
		}
		if hash == "" {
			fields := strings.FieldsSeq(line)
			var header [4]string
			i := 0
			for field := range fields {
				if i == len(header) {
					return nil, nil, invalid
				}
				header[i] = field
				i++
			}
			hash = header[0]
			start, _ = strconv.Atoi(header[2])
			count, _ = strconv.Atoi(header[3])
			if (len(hash) != 40 && len(hash) != 64) || start < 1 || count < 1 || count > lineCount-start+1 {
				return nil, nil, invalid
			}
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "author":
			author = value
		case "author-time":
			seconds = value
		case "summary":
			subject = value
		case "filename":
			id := ids[hash]
			if strings.TrimLeft(hash, "0") == "" {
				id = 1
			} else if id == 0 {
				stamp, err := strconv.ParseInt(seconds, 10, 64)
				if err != nil {
					return nil, nil, invalid
				}
				label := time.Unix(stamp, 0).Local().Format("2006-01-02") + "  " + author
				color, _ := strconv.ParseUint(hash[:8], 16, 32)
				id = uint32(len(commits))
				ids[hash] = id
				commits = append(commits, gitAnnotation{label: label, detail: label + "\n" + subject + "\n" + hash, color: uint8(color % sourceGraphColorCount)})
			}
			for i := start - 1; i < start-1+count; i++ {
				if lines[i] != 0 {
					return nil, nil, invalid
				}
				lines[i] = id
			}
			total += count
			hash, author, seconds, subject = "", "", "", ""
		}
	}
	if hash != "" || total != lineCount {
		return nil, nil, invalid
	}
	return lines, commits, nil
}

func (a *pencodeGitAnnotations) annotation(line int) (gitAnnotation, uint32) {
	if line < 1 || line > len(a.result.lines) {
		return gitAnnotation{}, 0
	}
	id := a.result.lines[line-1]
	return a.result.commits[id], id
}
