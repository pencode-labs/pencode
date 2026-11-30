package workbench

import (
	"fmt"
	"strconv"
	"strings"
)

func (a *workspaceModel) renderSourceTabs(b *sourceVNodeView) {
	s := a.sourceState()
	b.open("section", "editor", "class", "sc-editor", "id", "sc-editor", "aria-label", "Code comparison editor")
	tab := s.activeTab()
	if tab == nil {
		b.close()
		return
	}
	b.open("div", "code", "id", "sc-code-panel", "class", "sc-code-panel", "role", "tabpanel", "aria-label", tab.Path)
	if tab.SubmoduleSummary != "" {
		b.open("pre", "submodule", "class", "sc-submodule-summary", "tabindex", "0", "aria-label", "Submodule changes")
		sourceDiffText(b, tab.SubmoduleSummary)
		b.close()
		b.close()
		b.close()
		return
	}
	if tab.Kind == "merge" && !tab.Binary {
		b.open("div", "toolbar", "class", "sc-toolbar")
		sourceButton(b, "sc-save-merge", "Complete Merge · Save & Stage", s.busy())
		sourceButton(b, "sc-accept:local", "Use Local File", s.busy())
		sourceButton(b, "sc-accept:incoming", "Use Incoming File", s.busy())
		b.close()
	}
	if tab.Binary {
		b.text("p", "binary", "Binary files cannot be displayed in the text editor.", "class", "muted")
	} else if tab.Kind == "merge" {
		conflicts := sourceConflicts(tab.Result)
		b.open("div", "conflicts", "class", "sc-conflict-actions", "aria-label", "Resolve conflicts")
		b.text("span", "count", fmt.Sprintf("%d unresolved conflicts", len(conflicts)))
		for i := range conflicts {
			b.open("div", strconv.Itoa(i), "class", "sc-toolbar")
			b.text("span", "label", fmt.Sprintf("Conflict %d", i+1))
			for _, choice := range []struct{ ID, Label string }{{"local", "Accept Local"}, {"incoming", "Accept Incoming"}, {"both", "Accept Both"}} {
				sourceButton(b, fmt.Sprintf("sc-resolve:%d:%s", i, choice.ID), choice.Label, s.busy())
			}
			b.close()
		}
		b.close()
		b.open("div", "merge", "class", "sc-merge")
		b.open("section", "local", "class", "sc-merge-side")
		b.text("h3", "label", "Local / Current", "class", "sc-heading")
		a.sourceCodeLines(b, tab, true)
		b.close()
		b.open("section", "result", "class", "sc-merge-result")
		b.text("label", "label", "Merge Result", "for", "sc-merge-result", "class", "sc-heading")
		b.open("textarea", "text", "id", "sc-merge-result", "class", "sc-result-input", "wrap", "soft", "spellcheck", "false", "aria-label", "Editable merge result")
		if s.busy() {
			b.attr("readonly", "")
		}
		b.content(tab.Result)
		b.close()
		b.close()
		b.open("section", "incoming", "class", "sc-merge-side")
		b.text("h3", "label", "Incoming", "class", "sc-heading")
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
		if tab.Kind == "merge" {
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
	if tab.Kind != "merge" {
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
		highlight.renderLine(b, text, number)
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
	b.open("div", "context", "id", "sc-context-menu", "class", "pencode-editor-context sc-context-menu", "role", "menu", "aria-label", "Git actions", "style", fmt.Sprintf("left:%gpx;top:%gpx", s.MenuX, s.MenuY))
	if s.MenuPath != "" {
		b.button("sc-use:local", "Use Current", "role", "menuitem")
		b.button("sc-use:incoming", "Use Incoming", "role", "menuitem")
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
	role := "dialog"
	if s.Notice != "" {
		role = "alertdialog"
	}
	b.open("section", "prompt", "class", "sc-prompt pencode-close-dialog", "role", role, "aria-modal", "true", "aria-labelledby", "sc-prompt-title", "aria-describedby", "sc-prompt-message")
	if s.Notice != "" {
		b.text("h2", "title", "Source Control", "id", "sc-prompt-title")
		b.text("p", "message", s.Notice, "id", "sc-prompt-message", "class", "pencode-close-message")
		b.open("div", "actions", "class", "pencode-close-actions")
		b.button("sc-notice-close", a.tr("确定"), "class", "pencode-close-save")
		b.close()
	} else {
		b.text("h2", "title", "Confirm Git Operation", "id", "sc-prompt-title")
		picker := s.promptBranches()
		var message string
		switch s.Prompt {
		case "merge", "rebase":
			if branch, ok := picker.branch(s.PromptHash); ok {
				message = "Merge branch “" + branch.Name + "” into current branch “" + picker.Current + "”?"
				if s.Prompt == "rebase" {
					message = "Rebase current branch “" + picker.Current + "” onto “" + branch.Name + "”? This rewrites the current branch's commits."
				}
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
		if message == "" {
			message = "Execute " + s.Prompt + "?"
		}
		b.text("p", "message", message, "id", "sc-prompt-message", "class", "pencode-close-message")
		deleting := s.Prompt == "delete-branch" || s.Prompt == "force-delete-branch"
		if s.Prompt == "discard-file" || s.Prompt == "discard-folder" {
			b.text("code", "path", s.PromptHash)
		} else if !deleting && s.Prompt != "rename-branch" && len(s.PromptHash) >= 40 {
			b.text("code", "hash", s.PromptHash)
		}
		if s.Prompt == "branch" || s.Prompt == "tag" || s.Prompt == "rename-branch" {
			b.input("sc-prompt-value", "Name", s.PromptValue)
		}
		b.open("div", "actions", "class", "pencode-close-actions")
		cancelLabel, confirmLabel, confirmClass := "Cancel", "Confirm", "pencode-close-save"
		if deleting {
			cancelLabel, confirmClass = a.tr("取消"), "danger"
		}
		if s.Prompt == "force-delete-branch" {
			confirmLabel = a.tr("强制删除")
		}
		b.button("sc-prompt-cancel", cancelLabel)
		b.button("sc-prompt-confirm", confirmLabel, "class", confirmClass)
		b.close()
	}
	b.close()
	b.close()
}
