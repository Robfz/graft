package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseName(t *testing.T) {
	tests := []struct {
		input string
		want  Unit
	}{
		{"fix-login", Unit{"robfz/fix-login", "fix-login"}},
		{"robfz/fix-login", Unit{"robfz/fix-login", "fix-login"}},
		{"fix/login", Unit{"robfz/fix/login", "fix-login"}},
		{"robfz/fix/login", Unit{"robfz/fix/login", "fix-login"}},
	}
	for _, tt := range tests {
		if got := parseName(tt.input); got != tt.want {
			t.Errorf("parseName(%q) = %+v, want %+v", tt.input, got, tt.want)
		}
	}
}

func TestRepoPaths(t *testing.T) {
	r := Repo{Main: "/dev/myrepo", Name: "myrepo"}
	if got := r.Path("fix-login"); got != "/dev/myrepo.worktrees/myrepo-fix-login" {
		t.Errorf("Path = %q", got)
	}
}

func TestParseWorktrees(t *testing.T) {
	porcelain := `worktree /dev/myrepo
HEAD 1111111111111111111111111111111111111111
branch refs/heads/main

worktree /dev/myrepo.worktrees/myrepo-fix-login
HEAD 2222222222222222222222222222222222222222
branch refs/heads/robfz/fix/login

worktree /dev/myrepo.worktrees/myrepo-spike
HEAD 3333333333333333333333333333333333333333
detached

worktree /dev/myrepo.worktrees/other-thing
HEAD 4444444444444444444444444444444444444444
branch refs/heads/other

worktree /elsewhere/myrepo-loose
HEAD 5555555555555555555555555555555555555555
branch refs/heads/loose
`
	got := parseWorktrees(porcelain, "/dev/myrepo.worktrees", "myrepo-")
	want := []Worktree{
		{Slug: "fix-login", Path: "/dev/myrepo.worktrees/myrepo-fix-login", Branch: "robfz/fix/login"},
		{Slug: "spike", Path: "/dev/myrepo.worktrees/myrepo-spike", Branch: "(detached)"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseWorktrees = %+v, want %+v", got, want)
	}
}

func TestWithin(t *testing.T) {
	tests := []struct {
		path, dir string
		want      bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b/c", "/a/b", true},
		{"/a/bc", "/a/b", false},
		{"/a", "/a/b", false},
		{"/a/..b", "/a", true},
	}
	for _, tt := range tests {
		if got := within(tt.path, tt.dir); got != tt.want {
			t.Errorf("within(%q, %q) = %v, want %v", tt.path, tt.dir, got, tt.want)
		}
	}
}

func TestParseArgs(t *testing.T) {
	flags := map[string]bool{"--base": true, "--force": false}
	pos, opts, err := parseArgs([]string{"fix", "--base", "main", "--force"}, flags)
	if err != nil || !reflect.DeepEqual(pos, []string{"fix"}) || opts["--base"] != "main" {
		t.Errorf("got %v %v %v", pos, opts, err)
	}
	if _, ok := opts["--force"]; !ok {
		t.Error("--force not set")
	}
	_, opts, err = parseArgs([]string{"--base=origin/dev", "x"}, flags)
	if err != nil || opts["--base"] != "origin/dev" {
		t.Errorf("got %v %v", opts, err)
	}
	pos, _, err = parseArgs([]string{"--", "--weird"}, flags)
	if err != nil || !reflect.DeepEqual(pos, []string{"--weird"}) {
		t.Errorf("got %v %v", pos, err)
	}
	for _, bad := range [][]string{{"--nope"}, {"--base"}, {"--force=1"}} {
		if _, _, err := parseArgs(bad, flags); err == nil {
			t.Errorf("parseArgs(%v) succeeded", bad)
		}
	}
}

// Samples of `rex block call ... process` output.
const (
	idleShell       = `{"last_exit":null,"child":{"pid":54130,"name":"login","path":"/usr/bin/login"},"foreground":{"pid":54132,"name":"zsh","path":"/bin/zsh"},"ancestors":[{"pid":54130,"name":"login","path":"/usr/bin/login"}]}`
	runningSleep    = `{"last_exit":null,"child":{"pid":54130,"name":"login","path":"/usr/bin/login"},"foreground":{"pid":54237,"name":"sleep","path":"/bin/sleep"},"ancestors":[{"pid":54132,"name":"zsh","path":"/bin/zsh"},{"pid":54130,"name":"login","path":"/usr/bin/login"}]}`
	runningSetup    = `{"last_exit":null,"child":{"pid":54375,"name":"bash","path":"/bin/bash"},"foreground":{"pid":54380,"name":"bash","path":"/bin/bash"},"ancestors":[{"pid":54375,"name":"bash","path":"/bin/bash"}]}`
	shellAfterSetup = `{"last_exit":null,"child":{"pid":54375,"name":"zsh","path":"/bin/zsh"},"foreground":{"pid":54375,"name":"zsh","path":"/bin/zsh"}}`
	noForeground    = `{"last_exit":0}`
	execProgram     = `{"last_exit":null,"child":{"pid":54130,"name":"login","path":"/usr/bin/login"},"foreground":{"pid":54132,"name":"vim","path":"/usr/bin/vim"},"ancestors":[{"pid":54130,"name":"login","path":"/usr/bin/login"}]}`
)

func TestRunsOnlyShell(t *testing.T) {
	tests := []struct {
		name, json string
		want       bool
	}{
		{"idle shell", idleShell, true},
		{"program running", runningSleep, false},
		{"setup running", runningSetup, false},
		{"shell after setup", shellAfterSetup, true},
		{"no foreground", noForeground, false},
		{"program started with exec", execProgram, false},
	}
	for _, tt := range tests {
		var p paneProcess
		if err := json.Unmarshal([]byte(tt.json), &p); err != nil {
			t.Fatal(err)
		}
		if got := p.runsOnlyShell(); got != tt.want {
			t.Errorf("%s: runsOnlyShell = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestPickAppClient(t *testing.T) {
	var resp struct{ Clients []rexClient }
	data := `{"clients":[
		{"client_id":"client:app","info":{"kind":"app"},"connection_state":"connected"},
		{"client_id":"client:noinfo","connection_state":"connected"},
		{"client_id":"client:cli","info":{"kind":"cli"},"connection_state":"connected"}]}`
	if err := json.Unmarshal([]byte(data), &resp); err != nil {
		t.Fatal(err)
	}
	if got, err := pickAppClient(resp.Clients); err != nil || got != "client:app" {
		t.Errorf("pickAppClient = %q, %v", got, err)
	}
	if _, err := pickAppClient(append(resp.Clients, resp.Clients[0])); err == nil {
		t.Error("two apps: want error")
	}
	if _, err := pickAppClient(resp.Clients[1:]); err == nil {
		t.Error("no app: want error")
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRepoFromLinkedWorktree(t *testing.T) {
	root := realPath(t.TempDir())
	main := filepath.Join(root, "myrepo")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, main, "init", "-q", "-b", "main")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	r := Repo{Main: main, Name: "myrepo"}
	wtPath := r.Path("fix-login")
	git(t, main, "worktree", "add", "-q", "--no-track", "-b", "robfz/fix/login", wtPath, "main")
	git(t, main, "worktree", "add", "-q", "-b", "elsewhere", filepath.Join(root, "elsewhere"), "main")

	sub := filepath.Join(wtPath, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveRepo(sub)
	if err != nil || got != r {
		t.Fatalf("resolveRepo = %+v, %v; want %+v", got, err, r)
	}

	wts, err := r.worktrees()
	want := []Worktree{{Slug: "fix-login", Path: wtPath, Branch: "robfz/fix/login"}}
	if err != nil || !reflect.DeepEqual(wts, want) {
		t.Fatalf("worktrees = %+v, %v; want %+v", wts, err, want)
	}
	if s := wts[0].status(); s != "clean" { // git ignores the empty sub/
		t.Errorf("status = %q, want clean", s)
	}
	if err := os.WriteFile(filepath.Join(wtPath, "new.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if s := wts[0].status(); s != "dirty" {
		t.Errorf("status with untracked file = %q, want dirty", s)
	}

	if err := r.validateBranch("robfz/fix/login"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"robfz/", "robfz/a..b", "robfz/a b", "robfz/x.lock"} {
		if err := r.validateBranch(bad); err == nil {
			t.Errorf("validateBranch(%q) succeeded", bad)
		}
	}

	if _, err := resolveRepo(root); err == nil {
		t.Error("resolveRepo outside a repo succeeded")
	}
}

func TestResolveRepoLayouts(t *testing.T) {
	root := realPath(t.TempDir())

	// Submodule: the common dir is <super>/.git/modules/sub.
	src, super := filepath.Join(root, "src"), filepath.Join(root, "super")
	git(t, root, "init", "-q", src)
	git(t, src, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, root, "init", "-q", super)
	git(t, super, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, super, "submodule", "add", "-q", src, "sub")
	sub := filepath.Join(super, "sub")
	subWT := filepath.Join(root, "sub-wt")
	git(t, sub, "worktree", "add", "-q", subWT)
	for _, dir := range []string{sub, subWT} {
		if got, err := resolveRepo(dir); err != nil || got.Main != sub {
			t.Errorf("resolveRepo(%s) = %+v, %v; want Main %s", dir, got, err, sub)
		}
	}

	// Separate git dir: found from the main checkout, refused from a linked worktree.
	sep := filepath.Join(root, "sep")
	git(t, root, "init", "-q", "--separate-git-dir="+filepath.Join(root, "sep-gitdir"), sep)
	git(t, sep, "commit", "-q", "--allow-empty", "-m", "init")
	sepWT := filepath.Join(root, "sep-wt")
	git(t, sep, "worktree", "add", "-q", sepWT)
	if got, err := resolveRepo(sep); err != nil || got.Main != sep {
		t.Errorf("resolveRepo(%s) = %+v, %v; want Main %s", sep, got, err, sep)
	}
	if _, err := resolveRepo(sepWT); err == nil {
		t.Errorf("resolveRepo(%s) succeeded", sepWT)
	}
}
