package workbench

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/internal/languagetool"
	"github.com/pencode-labs/pencode/protocol"
)

const (
	toolOptionsRoot    = ".pencode"
	languageOptionsDir = toolOptionsRoot + "/lsp"
	debugOptionsDir    = toolOptionsRoot + "/dap"
)

func toolOptionsPath(directory, id string) string {
	return directory + "/" + id + ".json"
}

func (m *workspaceModel) openProjectToolOptions(id string) {
	project := m.activeProjectState()
	if project == nil || project.Loose {
		return
	}
	directory := languageOptionsDir
	if languagetool.IsDebugAdapter(id) {
		directory = debugOptionsDir
	}
	name := toolOptionsPath(directory, id)
	var err error
	switch {
	case project.Files[name] != nil:
		err = m.requestFileOpen(project, name, false, true, nil)
	case m.fileIOMutating(project):
		err = errors.New(m.tr("请等待文件操作完成"))
	default:
		err = m.submitFileIO(&fileIOJob{
			kind: fileToolOptions, project: project, workspace: project.workspace.ID,
			relative: name, reveal: true,
		})
		if err == nil {
			m.cancelFileOpens()
			m.setProjectStatus(project, m.tr("正在打开 ")+path.Base(name)+"…")
		}
	}
	if err != nil {
		m.reportLanguageTool(id, "[Error]", fmt.Sprintf(m.tr("操作失败：%v"), err))
		return
	}
	m.settingsOpen = false
}

func openOrCreateToolOptions(j *fileIOJob) (*client.Document, string, error) {
	document, content, err := j.backend.OpenDocument(j.ctx, j.workspace, j.relative, protocol.DocumentText)
	if failure, ok := errors.AsType[*protocol.Error](err); !ok || failure.Code != protocol.NotFound {
		return document, content, err
	}
	directory := path.Dir(j.relative)
	// Existing directories are fine. Creating the document reports any blocked path.
	_ = j.backend.Create(j.ctx, j.workspace, path.Dir(directory), true)
	_ = j.backend.Create(j.ctx, j.workspace, directory, true)
	const initial = "{}\n"
	document, err = j.backend.CreateDocument(j.ctx, j.workspace, j.relative, snapshotText(initial))
	if err == nil {
		return document, initial, nil
	}
	// Another window or process may have created the file after the first open.
	if document, content, openErr := j.backend.OpenDocument(j.ctx, j.workspace, j.relative, protocol.DocumentText); openErr == nil {
		return document, content, nil
	}
	return nil, "", err
}

func readProjectToolOptions(ctx context.Context, backend *client.Client, root, directory, id string) (languagetool.Options, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name := toolOptionsPath(directory, id)
	data, err := backend.WorkFile(ctx, root, name)
	if err != nil {
		return languagetool.Options{}, fmt.Errorf("%s: %w", name, err)
	}
	options, err := languagetool.ParseOptions(data, directory == debugOptionsDir)
	if err != nil {
		return languagetool.Options{}, fmt.Errorf("%s: %w", name, err)
	}
	return options, nil
}

func (m *workspaceModel) refreshProjectLanguageOptions(root string, files []protocol.FileEvent, reset bool) {
	if m.languages == nil || len(m.languages.sessions) == 0 {
		return
	}
	var ids []string
	for _, file := range files {
		if file.Path == toolOptionsRoot || file.Path == languageOptionsDir {
			reset = true
			break
		}
		if name, ok := strings.CutPrefix(file.Path, languageOptionsDir+"/"); ok && !strings.ContainsRune(name, '/') {
			if id, ok := strings.CutSuffix(name, ".json"); ok {
				ids = append(ids, id)
			}
		}
	}
	if reset || len(ids) != 0 {
		m.stopLanguageSessions(func(key pencodeLanguageKey, server *extensions.LanguageServer) bool {
			return key.root == root && strings.HasPrefix(key.id, "builtin/") && (reset || slices.Contains(ids, server.LocalID))
		})
	}
}
