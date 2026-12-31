package workbench

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

func (a *workspaceModel) renderSourceTabs(b *sourceVNodeView) {
	a.renderSourceTab(b, a.sourceState().activeTab())
}

func (a *workspaceModel) renderSourceTab(b *sourceVNodeView, tab *sourceTab) {
	s := a.sourceState()
	if tab != nil && tab.graph != nil {
		b.open("section", "code-graph", "class", "sc-editor cg-editor", "role", "tabpanel", "aria-label", a.tr("代码图谱"))
		tab.graph.render(a, b)
		b.close()
		return
	}
	b.open("section", "editor", "class", "sc-editor", "id", "sc-editor", "aria-label", "Code comparison editor")
	if tab == nil {
		b.close()
		return
	}
	b.open("div", "code", "id", "sc-code-panel", "class", "sc-code-panel", "role", "tabpanel", "aria-label", tab.Path)
	if tab.branches != nil {
		tab.branches.render(b)
	} else if tab.SubmoduleSummary != "" {
		b.open("pre", "submodule", "class", "sc-submodule-summary", "tabindex", "0", "aria-label", "Submodule changes")
		sourceDiffText(b, tab.SubmoduleSummary)
		b.close()
	} else if tab.Binary {
		b.text("p", "binary", "Binary files cannot be displayed in the text editor.", "class", "muted")
	} else if tab.Kind == "merge" {
		a.renderMergeToolbar(b, tab)
		b.open("div", "merge", "class", "sc-merge")
		b.open("section", "local", "class", "sc-merge-side")
		a.mergeSideHeading(b, "local", "当前版本", "使用整个当前文件")
		a.sourceCodeLines(b, tab, true)
		b.close()
		b.open("section", "result", "class", "sc-merge-result")
		b.text("label", "label", a.tr("合并结果"), "for", "sc-merge-result", "class", "sc-heading")
		b.open("div", "body", "class", "sc-merge-result-body")
		a.renderMergeGutter(b, tab.mergeSelection(), "local")
		b.open("textarea", "text", "id", "sc-merge-result", "class", "sc-result-input", "wrap", "off", "spellcheck", "false", "aria-label", a.tr("合并结果"))
		if s.busy() {
			b.attr("readonly", "")
		}
		b.content(tab.Result)
		b.close()
		a.renderMergeGutter(b, tab.mergeSelection(), "incoming")
		b.close()
		b.close()
		b.open("section", "incoming", "class", "sc-merge-side")
		a.mergeSideHeading(b, "incoming", "传入版本", "使用整个传入文件")
		a.sourceCodeLines(b, tab, false)
		b.close()
		b.close()
	} else {
		b.open("div", "headings", "class", "sc-diff-headings")
		left, right := "Original · Index", "Modified · Working Tree"
		if tab.Kind == "staged" {
			left, right = "Original · HEAD", "Staged · Index"
		}
		if tab.Kind == "history" {
			left, right = "Parent", "Commit · "+tab.Revision[:8]
		}
		if tab.Kind == "local-history" {
			left, right = a.tr("本地历史")+" · "+tab.Revision, a.tr("当前文件")
		}
		b.text("h3", "left", left, "class", "sc-heading")
		b.text("div", "separator", "", "class", "sc-diff-gutter-heading", "aria-hidden", "true")
		b.text("h3", "right", right, "class", "sc-heading")
		b.text("div", "overview", "", "class", "sc-diff-overview-heading", "aria-hidden", "true")
		b.close()
		b.open("div", "diff-panes", "class", "sc-diff-panes")
		a.sourceCodeLines(b, tab, true)
		a.renderDiffGutter(b, tab)
		a.sourceCodeLines(b, tab, false)
		a.renderSourceOverview(b, tab)
		b.close()
	}
	b.close()
	b.close()
}

// Both rails follow the result's marker lines. Repeated source text and
// one-sided deletions therefore target the same conflict as the visible marker.
func (a *workspaceModel) renderMergeGutter(b *sourceVNodeView, m *sourceMergeSelection, side string) {
	id := "sc-merge-gutter-" + side
	label := "将左侧版本合入此冲突"
	if side == "incoming" {
		label = "将右侧版本合入此冲突"
	}
	label = a.tr(label)
	b.open("div", id, "id", id, "class", "sc-merge-gutter", "role", "group", "aria-label", label)
	b.open("div", "track", "id", id+"-track", "class", "sc-merge-gutter-track", "style", m.gutterTop)
	start := sort.Search(len(m.conflicts), func(i int) bool { return m.conflicts[i].Row >= m.gutterWindow.First })
	for _, conflict := range m.conflicts[start:] {
		if conflict.Row >= m.gutterWindow.End {
			break
		}
		offset := strconv.Itoa(conflict.Start)
		b.open("div", offset, "class", "sc-diff-block-action", "style", fmt.Sprintf("top:%dpx", conflict.Row*20))
		a.sourceIconButton(b, "sc-merge-take:"+side+":"+offset, label, "arrow-right", a.sourceState().busy(), "")
		b.close()
	}
	b.close()
	b.close()
}

func (a *workspaceModel) renderMergeToolbar(b *sourceVNodeView, tab *sourceTab) {
	m := tab.mergeSelection()
	busy := a.sourceState().busy()
	b.open("div", "toolbar", "id", "sc-merge-toolbar", "class", "sc-merge-toolbar", "role", "group", "aria-label", a.tr("合并冲突"))
	if n := len(m.conflicts); n > 0 {
		b.text("span", "count", fmt.Sprintf(a.tr("冲突 %d / %d"), m.index+1, n))
		a.sourceIconButton(b, "sc-conflict-prev", a.tr("上一个冲突"), "chevron-down", busy || n == 1, "sc-conflict-prev")
		a.sourceIconButton(b, "sc-conflict-next", a.tr("下一个冲突"), "chevron-down", busy || n == 1, "")
		b.open("div", "choices", "class", "sc-conflict-choices")
		sourceButton(b, "sc-resolve:local", a.tr("采用当前"), busy)
		sourceButton(b, "sc-resolve:incoming", a.tr("采用传入"), busy)
		sourceButton(b, "sc-resolve:both", a.tr("保留双方"), busy)
		b.close()
	} else {
		label := "冲突已解决"
		if m.markers {
			label = "仍有冲突标记"
		}
		b.text("span", "status", a.tr(label), "role", "status")
	}
	b.open("button", "complete", "id", "sc-save-merge", "type", "button", "title", a.tr("保存合并结果并暂存"))
	if busy || m.markers {
		b.attr("disabled", "")
	}
	b.content(a.tr("完成合并"))
	b.close()
	b.close()
}

func (a *workspaceModel) mergeSideHeading(b *sourceVNodeView, side, label, action string) {
	b.open("div", "heading", "class", "sc-merge-heading")
	b.text("h3", "label", a.tr(label), "class", "sc-heading")
	a.sourceIconButton(b, "sc-accept:"+side, a.tr(action), "copy", a.sourceState().busy(), "")
	b.close()
}

func (a *workspaceModel) sourceCodeLines(b *sourceVNodeView, tab *sourceTab, left bool) {
	side := 1
	if left {
		side = 0
	}
	id := diffViewports[side]
	b.open("div", id+"-pane", "class", "sc-code-pane")
	b.open("div", id, "id", id, "class", "sc-code-scroll", "tabindex", "0", "aria-label", "Code lines")
	// Both sides retain the full document's width outside the visible window.
	b.open("div", "height", "class", "sc-code-height", "style", fmt.Sprintf("height:%dpx;width:%dpx", (len(tab.Rows)+1)*20, tab.CodeColumns*8+10))
	b.open("div", "window", "class", "sc-code-window", "style", fmt.Sprintf("top:%dpx", tab.FirstRow*20))
	first, end := min(tab.FirstRow, len(tab.Rows)), min(len(tab.Rows), tab.FirstRow+160)
	var numbers strings.Builder
	numbers.Grow((end - first) * 8)
	var digits [20]byte
	for i := first; i < end; i++ {
		row := tab.Rows[i]
		text, number, kind := row.Right, row.RightNumber, row.RightKind
		if left {
			text, number, kind = row.Left, row.LeftNumber, row.LeftKind
		}
		if number > 0 {
			numbers.Write(strconv.AppendInt(digits[:0], int64(number), 10))
		}
		numbers.WriteByte('\n')
		highlight := &tab.Highlight[side]
		if tab.Kind == "merge" || b.prefix != "" {
			sourceCodeCell(b, strconv.Itoa(i), text, number, kind, highlight)
		} else {
			sourceCodeCell(b, strconv.Itoa(i), "", number, kind, nil)
			for index, change := range row.Changes {
				if change.Start[side] == change.End[side] {
					continue
				}
				style := change.Style[side]
				if style == "" {
					style = "display:none"
				}
				id := sourceInlineID(side, i, index)
				b.text("span", id, "", "id", id, "class", "sc-inline-change "+kind.class(), "aria-hidden", "true", "style", style)
			}
		}
	}
	b.close()
	if tab.Kind != "merge" && b.prefix == "" {
		label := "Original code (read only)"
		if !left {
			label = "Modified code"
		}
		class := "sc-code-input"
		if h := &a.languageUI.hover; h.link && h.file == tab.languageFiles[side] {
			class += " pencode-editor-link"
		}
		b.open("textarea", "input", "id", diffInputs[side], "class", class, "wrap", "soft", "spellcheck", "false", "aria-label", label)
		if left || !tab.editable() {
			b.attr("readonly", "")
		}
		// bindSourceDiffControls supplies the live value, as in the file editor.
		// Authored text would also shape the entire document in HTML layout.
		b.close()
	}
	b.close()
	b.close()
	// Keep the gutter outside the horizontal viewport; only its vertical offset
	// follows the code, including when the virtual row window is replaced.
	b.open("div", "gutter", "class", "sc-code-gutter", "aria-hidden", "true")
	b.open("div", "gutter-track", "id", id+"-gutter-track", "class", "sc-code-gutter-track")
	b.text("pre", "numbers", numbers.String(), "id", id+"-numbers", "class", "sc-line-numbers", "style", fmt.Sprintf("top:%dpx", tab.FirstRow*20))
	b.close()
	b.close()
	b.close()
}

func sourceCodeCell(b *sourceVNodeView, key, text string, number int, kind sourceDiffKind, highlight *sourceHighlight) {
	class := kind.class()
	if number == 0 {
		class = "empty"
	}
	b.open("div", key, "class", "sc-code-line "+class)
	b.open("code", "text", "class", "sc-line-text")
	if highlight != nil {
		highlight.renderLine(b, text, number, 0)
	}
	b.close()
	b.close()
}

func (a *workspaceModel) renderDiffGutter(b *sourceVNodeView, tab *sourceTab) {
	b.open("div", "gutter", "id", "sc-diff-gutter", "class", "sc-diff-gutter", "aria-label", "Diff block actions")
	b.open("div", "track", "id", "sc-diff-gutter-track", "class", "sc-diff-gutter-track")
	end := min(len(tab.Rows), tab.FirstRow+160)
	for index, block := range tab.Blocks {
		if block.EndRow <= tab.FirstRow || block.FirstRow >= end {
			continue
		}
		b.open("div", strconv.Itoa(index), "class", "sc-diff-block-action", "style", fmt.Sprintf("top:%dpx", max(block.FirstRow, tab.FirstRow)*20))
		if tab.editable() {
			a.sourceIconButton(b, "sc-revert-block:"+strconv.Itoa(index), "Revert block", "arrow-right", a.sourceState().Done != nil || tab.DiffContent != tab.Result, "")
		}
		b.close()
	}
	b.close()
	b.close()
}

var sourceCommitActions = []struct{ ID, Label string }{
	{"copy", "Copy Commit Hash"},
	{"checkout", "Checkout Commit (Detached)"}, {"branch", "Create Branch Here…"}, {"tag", "Create Tag…"},
	{"merge", "Merge into Current Branch…"}, {"cherry-pick", "Cherry-pick Commit…"}, {"revert", "Revert Commit…"},
	{"reset-soft", "Reset to Here (Soft)…"}, {"reset-mixed", "Reset to Here (Mixed)…"},
}

func (a *workspaceModel) renderSourceMenu(b *sourceVNodeView) {
	s := a.sourceState()
	if s.toolsMenuOpen() {
		b.open("div", "tools-menu", "id", "sc-context-menu", "class", "pencode-editor-context sc-context-menu", "role", "menu", "aria-labelledby", "sc-tools-more", "style", s.toolsMenuStyle)
		for _, tool := range a.sourceToolsKey().actions() {
			if tool.disabled {
				b.button(tool.menuID, tool.label, "role", "menuitem", "disabled", "")
			} else {
				b.button(tool.menuID, tool.label, "role", "menuitem")
			}
		}
		b.close()
		return
	}
	b.open("div", "context", "id", "sc-context-menu", "class", "pencode-editor-context sc-context-menu", "role", "menu", "aria-label", "Git actions", "style", fmt.Sprintf("left:%gpx;top:%gpx", s.MenuX, s.MenuY))
	if s.MenuPath != "" {
		b.attr("data-file-menu", "")
	}
	if !strings.HasSuffix(s.MenuPath, "/") {
		b.button("sc-op:code-graph", a.tr("查看代码图谱"), "role", "menuitem")
	}
	if s.menuCompare != "" {
		if tab := s.activeTab(); tab != nil && tab.Key == s.menuCompare {
			b.button("sc-op:copy", "Copy Commit Hash", "role", "menuitem")
			b.open("button", "pick", "id", "sc-op:cherry-pick", "type", "button", "role", "menuitem")
			if reason := tab.branches.pickDisabled(s); reason != "" {
				b.attr("disabled", "")
				b.attr("title", reason)
			}
			b.content("Cherry-pick Commit…")
			b.close()
		}
		b.close()
		return
	}
	if s.MenuPath != "" {
		if s.menuGroup == "merge" {
			b.button("sc-use:local", a.tr("使用当前"), "role", "menuitem")
			b.button("sc-use:incoming", a.tr("使用远程"), "role", "menuitem")
		}
		b.close()
		return
	}
	for _, action := range sourceCommitActions {
		b.button("sc-op:"+action.ID, action.Label, "role", "menuitem")
	}
	b.close()
}

func (a *workspaceModel) renderSourcePrompt(b *sourceVNodeView) {
	s := a.sourceState()
	b.open("div", "backdrop", "class", "sc-backdrop pencode-close-overlay")
	if s.Notice != "" {
		a.renderSourceNotice(b, s)
	} else {
		b.open("section", "prompt", "class", "sc-prompt pencode-close-dialog", "role", "dialog", "aria-modal", "true", "aria-labelledby", "sc-prompt-title", "aria-describedby", "sc-prompt-message")
		picker := s.promptBranches()
		var message string
		switch s.Prompt {
		case "cherry-pick":
			if s.promptPicker != nil {
				message = "Cherry-pick this commit into “" + picker.Current + "”?"
			}
		case "rebase":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = "Rebase current branch “" + picker.Current + "” onto “" + branch.Name + "”? This rewrites the current branch's commits."
			}
		case "branch":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = a.tr("基于分支 “") + branch.Name + a.tr("” 创建并切换到新分支：")
			}
		case "tag":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = a.tr("在分支 “") + branch.Name + a.tr("” 的最新提交上创建标签：")
			}
		case "rename-branch":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = a.tr("重命名本地分支 “") + branch.Name + "”："
			}
		case "delete-branch":
			if branch, ok := picker.branch(s.PromptHash); ok {
				if branch.Remote {
					message = a.tr("从远程仓库删除分支 “") + branch.Name + a.tr("”？此操作会影响其他协作者，本地分支将保留。")
				} else {
					message = fmt.Sprintf(a.tr("删除本地分支 “%s”？"), branch.Name)
				}
			}
		case "force-delete-branch":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = fmt.Sprintf(a.tr("本地分支 “%s” 尚未完全合并。强制删除可能使未合并的提交无法找回。"), branch.Name)
			}
		case "discard-tabs":
			message = a.tr("丢弃所选标签页尚未保存的比较或合并编辑内容并关闭？")
		case "discard-tab":
			message = a.tr("丢弃此标签页尚未保存的编辑内容？")
		case "discard-file":
			message = a.tr("放弃此文件的未暂存修改？此操作无法撤销。")
		case "discard-folder":
			message = a.tr("放弃此文件夹下所有文件的未暂存修改？此操作无法撤销。")
		case "discard-all":
			message = a.tr("放弃所有未暂存修改并删除未跟踪文件？此操作无法撤销。")
		case "local":
			message = a.tr("使用本地完整文件替换合并结果？结果仍需保存并暂存。")
		case "incoming":
			message = a.tr("使用传入的完整文件替换合并结果？结果仍需保存并暂存。")
		case "reset-soft":
			message = a.tr("将当前分支移动到该提交，保留索引和工作区中的修改？")
		case "reset-mixed":
			message = a.tr("将当前分支移动到该提交并取消暂存，保留工作区文件？")
		case "abort":
			message = a.tr("取消当前合并？合并期间的解决结果将被丢弃。")
			if s.Snapshot.Rebasing {
				message = "Abort the current rebase? Resolutions made during the rebase will be discarded."
			}
		case "checkout":
			message = a.tr("以 detached HEAD 模式检出此提交？")
		case "push":
			message = a.tr("将当前分支的提交推送至已配置的远程仓库？")
		case "pull":
			message = a.tr("从远程拉取并仅以 fast-forward 方式更新当前分支？")
		}
		deleting := s.Prompt == "delete-branch" || s.Prompt == "force-delete-branch"
		cancelLabel, confirmLabel, confirmClass := "Cancel", "Confirm", "pencode-close-save"
		if s.Prompt == "merge" {
			a.renderMergePrompt(b, s, picker.Current)
			cancelLabel, confirmLabel = a.tr("取消"), a.tr("合并")
		} else {
			b.text("h2", "title", "Confirm Git Operation", "id", "sc-prompt-title")
			if message == "" {
				message = "Execute " + s.Prompt + "?"
			}
			b.text("p", "message", message, "id", "sc-prompt-message", "class", "pencode-close-message")
			if s.Prompt == "discard-file" || s.Prompt == "discard-folder" {
				b.text("code", "path", s.PromptHash)
			} else if !deleting && s.Prompt != "rename-branch" && len(s.PromptHash) >= 40 {
				b.text("code", "hash", s.PromptHash)
			}
			if s.Prompt == "branch" || s.Prompt == "tag" || s.Prompt == "rename-branch" {
				b.input("sc-prompt-value", "Name", s.PromptValue)
			}
		}
		b.open("div", "actions", "class", "pencode-close-actions")
		if deleting {
			cancelLabel, confirmClass = a.tr("取消"), "danger"
		}
		if s.Prompt == "force-delete-branch" {
			confirmLabel = a.tr("强制删除")
		}
		b.button("sc-prompt-cancel", cancelLabel)
		b.button("sc-prompt-confirm", confirmLabel, "class", confirmClass)
		b.close()
		b.close()
	}
	b.close()
}

func (a *workspaceModel) renderMergePrompt(b *sourceVNodeView, s *pencodeSourceControl, target string) {
	revision, branch := s.PromptHash, s.mergeBranch
	label, source := "源分支", branch.Name
	if branch.Ref == "" {
		label = "源提交"
		for _, commit := range s.graphWindow() {
			if commit.Hash == revision {
				source = commit.Subject
				break
			}
		}
	}
	if target == "" {
		target = "HEAD"
	}
	b.text("h2", "title", a.tr("确认合并"), "id", "sc-prompt-title")
	b.open("div", "message", "id", "sc-prompt-message", "class", "sc-merge-direction")
	b.open("div", "from", "class", "sc-merge-ref")
	b.text("span", "label", a.tr(label))
	if source != "" {
		b.text("strong", "source", source, "id", "sc-merge-source")
	}
	if branch.Ref != revision {
		b.text("code", "hash", revision[:min(8, len(revision))], "title", revision)
	}
	b.close()
	b.open("div", "into", "class", "sc-merge-ref")
	b.text("span", "label", a.tr("合并到"))
	b.text("strong", "target", target, "id", "sc-merge-target")
	b.close()
	b.close()
}

func (a *workspaceModel) renderSourceNotice(b *sourceVNodeView, s *pencodeSourceControl) {
	files := s.noticeFiles
	title := "源代码管理"
	if len(files) > 0 && s.Notice == a.tr(sourceUnresolvedMessage) {
		title = "暂存前需解决冲突"
	} else {
		files = nil
	}
	b.open("section", "notice", "class", "pencode-close-dialog pencode-save-dialog sc-notice", "role", "alertdialog", "aria-modal", "true", "aria-labelledby", "sc-prompt-title", "aria-describedby", "sc-prompt-message")
	b.open("header", "heading", "class", "pencode-save-heading")
	b.text("h2", "title", a.tr(title), "id", "sc-prompt-title")
	b.close()
	b.open("div", "body", "class", "pencode-save-body")
	if len(files) == 0 {
		b.text("p", "message", s.Notice, "id", "sc-prompt-message", "class", "pencode-close-message")
	} else {
		b.text("p", "message", fmt.Sprintf(a.tr("选择文件以打开合并编辑器（%d）"), len(files)), "id", "sc-prompt-message")
		for i, file := range files {
			id := "sc-notice-file:" + strconv.Itoa(i)
			b.open("button", file, "id", id, "type", "button", "class", "sc-notice-file", "title", file, "aria-label", file)
			a.sourceFileIcon(b, "icon", path.Base(file), false, false)
			b.open("span", "details", "class", "sc-notice-details")
			b.text("strong", "name", path.Base(file))
			if dir := path.Dir(file); dir != "." {
				b.text("span", "dir", dir)
			}
			b.close()
			a.sourceIcon(b, "open", "chevron-right", "")
			b.close()
		}
	}
	b.close()
	b.open("footer", "actions", "class", "pencode-close-actions")
	b.button("sc-notice-close", a.tr("关闭"), "class", "pencode-close-save")
	b.close()
	b.close()
}
