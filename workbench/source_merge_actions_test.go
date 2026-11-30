package workbench

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func sourceTestConflict(t *testing.T, extra ...string) (sourceRepository, string) {
	t.Helper()
	r := sourceTestRepository(t)
	name := "resources/conflict.txt"
	files := append([]string{name}, extra...)
	for _, file := range files {
		sourceTestWrite(t, r, file, "base\n")
	}
	sourceTestGit(t, r, "add", "--all")
	sourceTestGit(t, r, "commit", "-m", "base")
	sourceTestGit(t, r, "switch", "-c", "incoming")
	for _, file := range files {
		sourceTestWrite(t, r, file, "incoming\n")
	}
	sourceTestGit(t, r, "commit", "-am", "incoming")
	sourceTestGit(t, r, "switch", "main")
	for _, file := range files {
		sourceTestWrite(t, r, file, "current\n")
	}
	sourceTestGit(t, r, "commit", "-am", "current")
	return r, name
}

func TestSourceControlStageAllMergeChanges(t *testing.T) {
	const second, third, unrelated = "second conflict.txt", "third conflict.txt", "unrelated.txt"
	r, first := sourceTestConflict(t, second, third)
	if _, err := r.command("merge", "incoming"); err == nil {
		t.Fatal("expected conflicts")
	}
	sourceTestWrite(t, r, first, "resolved\n")
	sourceTestWrite(t, r, unrelated, "unrelated change\n")
	m := &workspaceModel{}
	s := m.sourceState()
	t.Cleanup(s.stop)
	s.Snapshot = sourceTestSnapshot(t, r)

	stage := func(id string) {
		t.Helper()
		m.sourceAction(id)
		if s.Done == nil {
			t.Fatalf("%s did not start staging", id)
		}
		select {
		case result := <-s.Done:
			s.Done <- result
			m.pollSourceResult(s, nil)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s timed out", id)
		}
	}

	stage("sc-stage-merge-all")
	if want := sourceUnresolvedMessage + "\n\n" + second + "\n" + third; s.Notice != want {
		t.Fatalf("notice = %q, want %q", s.Notice, want)
	}
	if len(s.Snapshot.Groups[0]) != 3 || len(s.Snapshot.Groups[1]) != 0 {
		t.Fatalf("blocked batch changed the index: %+v", s.Snapshot.Groups)
	}
	m.sourceAction("sc-notice-close")
	stage("sc-stage-all")
	if s.Notice != "" || len(s.Snapshot.Groups[0]) != 3 || len(s.Snapshot.Groups[1]) != 1 || s.Snapshot.Groups[1][0].Path != unrelated {
		t.Fatalf("ordinary staging touched the merge group: notice=%q groups=%+v", s.Notice, s.Snapshot.Groups)
	}
	sourceTestGit(t, r, "restore", "--staged", "--", unrelated)
	sourceTestWrite(t, r, second, "resolved\n")
	sourceTestWrite(t, r, third, "resolved\n")
	stage("sc-stage-merge-all")
	if s.Notice != "" || len(s.Snapshot.Groups[0]) != 0 || len(s.Snapshot.Groups[1]) != 3 ||
		len(s.Snapshot.Groups[2]) != 1 || s.Snapshot.Groups[2][0].Path != unrelated {
		t.Fatalf("unexpected merge staging result: notice=%q groups=%+v", s.Notice, s.Snapshot.Groups)
	}
}

func TestSourceControlMergeGraphCommit(t *testing.T) {
	for _, tc := range [...]struct {
		name, ref, subject string
	}{
		{"local", "refs/heads/fix/合并,标题", "Merge branch 'fix/合并,标题' into main"},
		{"remote", "refs/remotes/origin/topic", "Merge remote-tracking branch 'origin/topic' into main"},
		{"unlabelled", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sourceTestRepository(t)
			sourceTestGit(t, r, "commit", "--allow-empty", "-m", "base")
			sourceTestGit(t, r, "switch", "--detach")
			sourceTestGit(t, r, "commit", "--allow-empty", "-m", "topic")
			topic := sourceTestGit(t, r, "rev-parse", "HEAD")
			sourceTestGit(t, r, "tag", "topic-tag")
			sourceTestGit(t, r, "switch", "main")
			sourceTestGit(t, r, "commit", "--allow-empty", "-m", "current")
			before := sourceTestGit(t, r, "rev-parse", "HEAD")
			if tc.ref != "" {
				sourceTestGit(t, r, "update-ref", "refs/remotes/origin/topic", topic)
				sourceTestGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/topic")
				sourceTestGit(t, r, "update-ref", tc.ref, topic)
			}
			m := &workspaceModel{projectPath: r.Root, backend: r.Backend}
			s := m.sourceState()
			t.Cleanup(s.stop)
			s.Snapshot = sourceTestSnapshot(t, r)
			s.MenuHash = topic
			m.sourceAction("sc-op:merge")
			if tc.name == "local" {
				// A ref update while the prompt is open must not change the merge parent.
				sourceTestGit(t, r, "update-ref", tc.ref, before)
			}
			m.sourceAction("sc-prompt-confirm")
			select {
			case result := <-s.Done:
				if result.Err != nil {
					t.Fatal(result.Err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("merge timed out")
			}
			if got := sourceTestGit(t, r, "show", "-s", "--format=%P", "HEAD"); got != before+" "+topic {
				t.Fatalf("unexpected merge parents: %s", got)
			}
			got := sourceTestGit(t, r, "show", "-s", "--format=%s", "HEAD")
			if tc.subject != "" && got != tc.subject || tc.subject == "" && !strings.HasPrefix(got, "Merge commit '"+topic+"'") {
				t.Fatalf("unexpected merge subject: %q", got)
			}
		})
	}
}

func TestSourceControlMergeConflictFeedback(t *testing.T) {
	r, _ := sourceTestConflict(t)
	m := &workspaceModel{projectPath: r.Root, backend: r.Backend}
	s := m.sourceState()
	s.Snapshot = sourceTestSnapshot(t, r)
	s.Prompt, s.PromptHash = "merge", "incoming"
	m.confirmSourceOperation()
	result := <-s.Done
	if result.Err == nil {
		t.Fatal("expected conflict")
	}
	s.Done <- result
	m.pollSourceResult(s, nil)
	defer s.stop()
	if s.Notice != "" || s.CommitMessage != "Merge from incoming" || len(s.Snapshot.Groups[0]) != 1 {
		t.Fatalf("notice=%q message=%q files=%v", s.Notice, s.CommitMessage, s.Snapshot.Files)
	}
	s.CommitMessage = "custom merge message"
	s.Done = make(chan sourceResult, 1)
	s.Done <- sourceResult{Snapshot: &s.Snapshot}
	m.pollSourceResult(s, nil)
	if s.CommitMessage != "custom merge message" {
		t.Fatal("refresh overwrote draft")
	}
	// Resolving/staging errors must still be shown even during a merge.
	result.Message = "Merge resolved and staged"
	if result.expectedGitError() {
		t.Fatal("save error was suppressed")
	}
}

func TestSourceControlPullConflictCommitMessage(t *testing.T) {
	r, name := sourceTestConflict(t)
	remote := t.TempDir()
	sourceTestGit(t, r, "init", "--bare", "-b", "main", remote)
	sourceTestGit(t, r, "remote", "add", "origin", remote)
	sourceTestGit(t, r, "push", "origin", "incoming:main")
	sourceTestGit(t, r, "branch", "--set-upstream-to=origin/main", "main")
	sourceTestGit(t, r, "branch", "-D", "incoming")
	t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
	t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
	app, m, _, state := languageInteractionFixture(t)
	editorContextClick(t, app, m, state, "status-source-control")
	sourceWait(t, app, m)
	s := m.sourceState()
	message, _ := m.fontResources.HTMLControl(m.surface, "sc-message")
	editorContextClick(t, app, m, state, "sc-message")
	state.Enqueue(input.Event{Kind: input.EventTextInput, Text: "x"})
	languageInteractionStep(t, app)
	state.Enqueue(input.Event{Kind: input.EventKeyDown, Key: input.KeyBackspace})
	state.Enqueue(input.Event{Kind: input.EventKeyUp, Key: input.KeyBackspace})
	languageInteractionStep(t, app)
	if s.CommitMessage != "" || !htmlui.ControlValueDirty(app.World, message) {
		t.Fatal("expected an empty, previously edited message field")
	}
	editorContextClick(t, app, m, state, sourceRepositoryActionPrefix+"pull:"+r.Root)
	sourceWait(t, app, m)
	const want = "Merge from origin/main"
	message, _ = m.fontResources.HTMLControl(m.surface, "sc-message")
	if got := htmlui.ControlValue(app.World, message); len(s.Snapshot.Groups[0]) != 1 || s.CommitMessage != want || got != want {
		t.Fatalf("conflicts=%v, draft=%q, input=%q, want %q", s.Snapshot.Groups[0], s.CommitMessage, got, want)
	}
}

func TestSourceControlMergeContextMenu(t *testing.T) {
	for _, side := range []string{"local", "incoming"} {
		t.Run(side, func(t *testing.T) {
			r, name := sourceTestConflict(t)
			if _, err := r.command("merge", "incoming"); err == nil {
				t.Fatal("expected conflict")
			}
			t.Setenv("ONIX_PENCODE_PROFILE_PROJECT", r.Root)
			t.Setenv("ONIX_PENCODE_PROFILE_FILE", name)
			app, m, _, state := languageInteractionFixture(t)
			editorContextClick(t, app, m, state, "status-source-control")
			sourceWait(t, app, m)
			s := m.sourceState()
			bounds := editorContextBounds(t, m, "sc-open:merge:"+url.PathEscape(name))
			zoom := float64(m.settings.Zoom) / 100
			x, y := float64(bounds.X+10)*zoom, float64(bounds.Y+10)*zoom
			state.Enqueue(input.Event{Kind: input.EventMouseMove, X: x, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseDown, Button: input.MouseRight, X: x, Y: y})
			state.Enqueue(input.Event{Kind: input.EventMouseUp, Button: input.MouseRight, X: x, Y: y})
			languageInteractionStep(t, app)
			if !s.MenuOpen || s.MenuPath != name {
				t.Fatal("merge menu did not open")
			}
			editorContextClick(t, app, m, state, "sc-use:"+side)
			sourceWait(t, app, m)
			want := "current\n"
			if side == "incoming" {
				want = "incoming\n"
			}
			data, err := r.workFile(name)
			if err != nil || string(data) != want || len(s.Snapshot.Groups[0]) != 0 {
				t.Fatalf("result=%q err=%v conflicts=%v", data, err, s.Snapshot.Groups[0])
			}
			if got := sourceTestGit(t, r, "show", ":"+name); got+"\n" != want {
				t.Fatalf("index=%q", got)
			}
			if s.CommitMessage != "Merge from incoming" {
				t.Fatal(s.CommitMessage)
			}
			if s.Snapshot.syncPending() {
				t.Fatal("unfinished merge offered synchronization")
			}
			editorContextClick(t, app, m, state, "sc-create-commit")
			sourceWait(t, app, m)
			if s.CommitMessage != "" || len(strings.Fields(sourceTestGit(t, r, "show", "-s", "--format=%P", "HEAD"))) != 2 {
				t.Fatal("resolved merge was not committed")
			}
		})
	}
}

func TestSourceControlPushRejectionFeedback(t *testing.T) {
	for _, message := range []string{"git push: [rejected] main -> main (fetch first)", "git push: [rejected] main -> main (non-fast-forward)", "git push: authentication failed"} {
		m := &workspaceModel{}
		s := m.sourceState()
		s.Done = make(chan sourceResult, 1)
		s.Done <- sourceResult{Err: errors.New(message), Message: "Git push completed"}
		m.pollSourceResult(s, nil)
		if (s.Notice == "") != sourcePushRejected(errors.New(message)) {
			t.Fatalf("unexpected notice for %q: %q", message, s.Notice)
		}
	}
}

func TestSourceControlPushRefreshesRemote(t *testing.T) {
	remote := sourceRepository{Root: t.TempDir(), Backend: newPencodeBackend(t)}
	opened, err := remote.Backend.OpenWorkspace(t.Context(), remote.Root)
	if err != nil {
		t.Fatal(err)
	}
	remote.Root = opened.Path
	sourceTestGit(t, remote, "init", "--bare", "-b", "main")
	local := sourceTestRepository(t)
	sourceTestGit(t, local, "commit", "--allow-empty", "-m", "base")
	sourceTestGit(t, local, "remote", "add", "origin", remote.Root)
	sourceTestGit(t, local, "push", "--set-upstream", "origin", "main")
	peer := sourceTestRepository(t)
	sourceTestGit(t, peer, "remote", "add", "origin", remote.Root)
	sourceTestGit(t, peer, "fetch")
	sourceTestGit(t, peer, "reset", "--hard", "origin/main")
	sourceTestGit(t, peer, "commit", "--allow-empty", "-m", "remote")
	sourceTestGit(t, peer, "push", "origin", "main")
	sourceTestGit(t, local, "commit", "--allow-empty", "-m", "local")
	m := &workspaceModel{projectPath: local.Root, backend: local.Backend}
	s := m.sourceState()
	s.Snapshot = sourceTestSnapshot(t, local)
	s.Prompt = "push"
	m.confirmSourceOperation()
	result := <-s.Done
	if !sourcePushRejected(result.Err) {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	s.Done <- result
	m.pollSourceResult(s, nil)
	defer s.stop()
	if s.Notice != "" || s.Snapshot.Sync != (sourceSyncStatus{Ahead: 1, Behind: 1}) || !s.Snapshot.syncPending() {
		t.Fatalf("notice=%q sync=%+v", s.Notice, s.Snapshot.Sync)
	}
}
