package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRex simulates the rex CLI: sessions live in $FAKE_DIR/sessions as
// "<id> <label>" lines, every call is appended to $FAKE_DIR/log, the pane
// process comes from $FAKE_DIR/process.json, and marker files make calls fail.
const fakeRex = `#!/bin/sh
d="$FAKE_DIR"
echo "$*" >> "$d/log"
[ -e "$d/down" ] && { echo "Error: server unreachable" >&2; exit 1; }
case "$1" in
ls)
	printf '{"sessions":['
	sep=
	while read -r id label; do printf '%s{"session_id":"%s","label":"%s"}' "$sep" "$id" "$label"; sep=,; done < "$d/sessions"
	echo ']}' ;;
new)
	echo "session:$2 $2" >> "$d/sessions"
	echo "{\"session_id\":\"session:$2\"}" ;;
kill)
	grep -v "^$2 " "$d/sessions" > "$d/sessions.tmp"; mv "$d/sessions.tmp" "$d/sessions" ;;
client)
	echo '{"clients":[{"client_id":"client:app","info":{"kind":"app"},"connection_state":"connected"}]}' ;;
block)
	case "$2" in
	ls) echo '{"blocks":[{"block_id":"block:1","creator_name":"com.superlogical.terminal"}]}' ;;
	call) cat "$d/process.json" ;;
	esac ;;
-C)
	[ -e "$d/select-fails" ] && { echo "Error: Remote Control is off" >&2; exit 1; } ;;
esac
exit 0
`

// fakeFzf picks the line starting with $FAKE_PICK, or cancels when it's empty.
const fakeFzf = `#!/bin/sh
[ -z "$FAKE_PICK" ] && exit 130
grep -m1 "^$FAKE_PICK "
`

const fakePbcopy = `#!/bin/sh
cat > "$FAKE_DIR/clipboard"
`

type env struct {
	t    *testing.T
	repo Repo
	fake string
}

// newEnv creates a repo cloned from a local origin, puts fake rex, fzf and
// pbcopy first on PATH, and runs the test from the main checkout.
func newEnv(t *testing.T) *env {
	root := realPath(t.TempDir())
	fake := filepath.Join(root, "fake")
	bin := filepath.Join(fake, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"rex": fakeRex, "fzf": fakeFzf, "pbcopy": fakePbcopy} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{t: t, fake: fake}
	e.write("sessions", "")
	e.write("process.json", idleShell)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DIR", fake)
	t.Setenv("FAKE_PICK", "")
	t.Setenv("REX_CLIENT", "")

	origin, main := filepath.Join(root, "origin.git"), filepath.Join(root, "myrepo")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	git(t, root, "clone", "-q", origin, main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, main, "push", "-q", "origin", "main")
	git(t, main, "remote", "set-head", "origin", "--auto")
	t.Chdir(main)
	e.repo = Repo{Main: main, Name: "myrepo"}
	return e
}

func (e *env) write(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.fake, name), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(e.fake, name))
	return string(data)
}

func (e *env) sessions() string { return strings.TrimSpace(e.read("sessions")) }

// rexCalls returns the rex invocations whose arguments start with prefix.
func (e *env) rexCalls(prefix string) []string {
	var calls []string
	for _, line := range strings.Split(e.read("log"), "\n") {
		if line != "" && strings.HasPrefix(line, prefix) {
			calls = append(calls, line)
		}
	}
	return calls
}

func (e *env) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (e *env) mustNew(name string) string {
	e.t.Helper()
	if err := cmdNew(e.repo, name, ""); err != nil {
		e.t.Fatalf("new %s: %v", name, err)
	}
	return e.repo.Path(parseName(name).Slug)
}

func TestNew(t *testing.T) {
	e := newEnv(t)
	path := e.mustNew("fix/login")

	if want := filepath.Join(filepath.Dir(e.repo.Main), "myrepo.worktrees", "myrepo-fix-login"); path != want || !e.exists(path) {
		t.Fatalf("worktree at %s, want %s", path, want)
	}
	if !e.repo.refExists("refs/heads/robfz/fix/login") {
		t.Error("branch robfz/fix/login not created")
	}
	if upstream, err := e.repo.git("config", "branch.robfz/fix/login.merge"); err == nil {
		t.Errorf("branch tracks %s", upstream)
	}
	if got := e.sessions(); got != "session:myrepo-fix-login myrepo-fix-login" {
		t.Errorf("sessions = %q", got)
	}
	if calls := e.rexCalls("new"); len(calls) != 1 || strings.Contains(calls[0], " -- ") {
		t.Errorf("rex new calls = %q, want a plain shell", calls)
	}
	if len(e.rexCalls("-C client:app do session.select session_id=session:myrepo-fix-login")) != 1 {
		t.Error("session not shown")
	}
	if got := e.read("clipboard"); got != path {
		t.Errorf("clipboard = %q, want %q", got, path)
	}
}

func TestNewRunsSetup(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.repo.Main, setupScript), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.mustNew("a")
	calls := e.rexCalls("new")
	if len(calls) != 1 || !strings.HasSuffix(calls[0], "-- sh -c "+setupThenShell+" sh "+e.repo.Main) {
		t.Errorf("rex new calls = %q, want the setup command", calls)
	}
}

func TestNewBase(t *testing.T) {
	e := newEnv(t)
	git(t, e.repo.Main, "commit", "-q", "--allow-empty", "-m", "local only")
	local, _ := e.repo.git("rev-parse", "HEAD")
	path := e.mustNew("from-origin")
	if head, _ := output(path, "git", "rev-parse", "HEAD"); head == local {
		t.Error("default base should be origin/HEAD, not the local commit")
	}
	if err := cmdNew(e.repo, "from-head", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if head, _ := output(e.repo.Path("from-head"), "git", "rev-parse", "HEAD"); head != local {
		t.Errorf("--base HEAD: worktree at %s, want %s", head, local)
	}
	if err := cmdNew(e.repo, "bad", "no-such-ref"); err == nil {
		t.Error("invalid --base accepted")
	}
}

func TestNewRefusals(t *testing.T) {
	e := newEnv(t)
	e.mustNew("taken")
	git(t, e.repo.Main, "branch", "robfz/local")
	git(t, e.repo.Main, "push", "-q", "origin", "main:robfz/remote")
	e.write("sessions", "session:x myrepo-labeled\n")
	before := e.rexCalls("new")

	for _, name := range []string{"taken", "robfz/taken", "local", "remote", "labeled", "bad..name"} {
		if err := cmdNew(e.repo, name, ""); err == nil {
			t.Errorf("new %s succeeded", name)
		}
	}
	if after := e.rexCalls("new"); len(after) != len(before) {
		t.Errorf("refused new created sessions: %q", after[len(before):])
	}
	for _, slug := range []string{"local", "remote", "labeled"} {
		if e.exists(e.repo.Path(slug)) {
			t.Errorf("refused new created %s", e.repo.Path(slug))
		}
	}
}

func TestNewWhenRexIsDown(t *testing.T) {
	e := newEnv(t)
	e.write("down", "")
	if err := cmdNew(e.repo, "a", ""); err == nil {
		t.Fatal("new succeeded without Rex")
	}
	if e.exists(e.repo.Path("a")) || e.repo.refExists("refs/heads/robfz/a") {
		t.Error("new created a worktree without Rex")
	}
}

func TestShowFailureIsNotAnError(t *testing.T) {
	e := newEnv(t)
	e.write("select-fails", "")
	path := e.mustNew("a")
	if e.sessions() == "" || e.read("clipboard") != path {
		t.Error("new should still create the session and copy the path")
	}
}

func TestGo(t *testing.T) {
	e := newEnv(t)
	path := e.mustNew("fix/login")

	e.write("sessions", "")
	e.write("clipboard", "")
	if err := cmdGo(e.repo, "fix-login"); err != nil {
		t.Fatal(err)
	}
	if e.sessions() == "" {
		t.Error("go didn't recreate the missing session")
	}
	if calls := e.rexCalls("new"); strings.Contains(calls[len(calls)-1], " -- ") {
		t.Errorf("go reran setup: %q", calls[len(calls)-1])
	}
	if e.read("clipboard") != path {
		t.Error("go didn't copy the path")
	}

	if err := cmdGo(e.repo, "nope"); err == nil {
		t.Error("go to a missing worktree succeeded")
	}

	e.write("down", "")
	e.write("clipboard", "")
	if err := cmdGo(e.repo, "robfz/fix/login"); err != nil {
		t.Errorf("go without Rex: %v", err)
	}
	if e.read("clipboard") != path {
		t.Error("go without Rex didn't copy the path")
	}
}

func TestPicker(t *testing.T) {
	e := newEnv(t)
	e.mustNew("a")
	path := e.mustNew("b")

	e.write("clipboard", "")
	if err := cmdGo(e.repo, ""); err != nil || e.read("clipboard") != "" {
		t.Errorf("cancelled picker: err %v, clipboard %q", err, e.read("clipboard"))
	}
	t.Setenv("FAKE_PICK", "b")
	if err := cmdGo(e.repo, ""); err != nil || e.read("clipboard") != path {
		t.Errorf("picker: err %v, clipboard %q, want %s", err, e.read("clipboard"), path)
	}
	if err := cmdRm(e.repo, "", false); err != nil || e.exists(path) {
		t.Errorf("rm via picker: err %v, worktree exists %v", err, e.exists(path))
	}
}

func TestRm(t *testing.T) {
	e := newEnv(t)
	path := e.mustNew("fix/login")

	if err := cmdRm(e.repo, "fix/login", false); err != nil {
		t.Fatal(err)
	}
	if e.exists(path) {
		t.Error("worktree not removed")
	}
	if e.sessions() != "" {
		t.Error("session not killed")
	}
	if !e.repo.refExists("refs/heads/robfz/fix/login") {
		t.Error("rm deleted the branch")
	}
}

// TestRmRefusals checks that each refusal leaves both the worktree and the session.
func TestRmRefusals(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(e *env, path string)
	}{
		{"cwd inside", func(e *env, path string) { e.t.Chdir(path) }},
		{"busy pane", func(e *env, _ string) { e.write("process.json", runningSleep) }},
		{"exec'd program", func(e *env, _ string) { e.write("process.json", execProgram) }},
		{"unreadable pane", func(e *env, _ string) { e.write("process.json", noForeground) }},
		{"untracked file", func(e *env, path string) {
			if err := os.WriteFile(filepath.Join(path, "new.txt"), nil, 0o644); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"rex down", func(e *env, _ string) { e.write("down", "") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			path := e.mustNew("a")
			tt.prepare(e, path)
			if err := cmdRm(e.repo, "a", false); err == nil {
				t.Fatal("rm succeeded")
			}
			if !e.exists(path) {
				t.Error("worktree removed")
			}
			if len(e.rexCalls("kill")) > 0 || e.sessions() == "" {
				t.Error("session killed")
			}
		})
	}
}

func TestRmForce(t *testing.T) {
	e := newEnv(t)
	path := e.mustNew("a")
	e.write("process.json", runningSleep)
	if err := os.WriteFile(filepath.Join(path, "new.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdRm(e.repo, "a", true); err != nil {
		t.Fatal(err)
	}
	if e.exists(path) || e.sessions() != "" {
		t.Error("rm --force left the worktree or the session")
	}
	if len(e.rexCalls("block call")) > 0 {
		t.Error("rm --force checked for running programs")
	}

	path = e.mustNew("b")
	e.write("down", "")
	if err := cmdRm(e.repo, "b", true); err != nil {
		t.Fatal(err)
	}
	if e.exists(path) {
		t.Error("rm --force without Rex left the worktree")
	}
}

func TestGitFailureIsReported(t *testing.T) {
	e := newEnv(t)
	path := e.mustNew("a")
	if err := os.WriteFile(filepath.Join(path, "new.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e.write("process.json", idleShell)
	var reported reportedError
	if err := cmdRm(e.repo, "a", false); !errors.As(err, &reported) {
		t.Errorf("err = %v, want a reportedError", err)
	}
}
