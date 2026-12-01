package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

const setupScript = ".worktree-setup"

// setupThenShell runs the setup script ($1 is the main checkout), then
// replaces itself with an interactive shell whatever the outcome. set -m runs
// the setup in its own process group, so it is the pane's foreground process
// (rm sees it running) and Ctrl-C stops only the setup, not the shell after it.
const setupThenShell = `set -m; "$1/` + setupScript + `" "$1"; exec "${SHELL:-/bin/sh}" -l`

func cmdNew(r Repo, input, base string) error {
	u := parseName(input)
	if err := r.validateBranch(u.Branch); err != nil {
		return err
	}

	if err := visible(r.Main, "git", "fetch", "origin"); err != nil {
		warn("git fetch origin failed; continuing with local refs")
	}

	if base != "" {
		// Resolved in the current directory, so that HEAD means the worktree graft runs from.
		sha, err := output("", "git", "rev-parse", "--verify", "--quiet", base+"^{commit}")
		if err != nil {
			return fmt.Errorf("base %q is not a valid commit", base)
		}
		base = sha
	} else {
		if !r.refExists("refs/remotes/origin/HEAD") {
			return errors.New("origin/HEAD does not exist; run: git remote set-head origin --auto")
		}
		base = "origin/HEAD"
	}

	path := r.Path(u.Slug)
	label := r.Label(u.Slug)
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	if r.refExists("refs/heads/" + u.Branch) {
		return fmt.Errorf("branch %s already exists", u.Branch)
	}
	if r.refExists("refs/remotes/origin/" + u.Branch) {
		return fmt.Errorf("remote branch origin/%s already exists", u.Branch)
	}
	// A second session with the same label would make lookups by label ambiguous.
	if id, err := findSession(label); err != nil {
		return err
	} else if id != "" {
		return fmt.Errorf("a Rex session labeled %s already exists", label)
	}

	if err := os.MkdirAll(r.WorktreesDir(), 0o755); err != nil {
		return err
	}
	if err := visible(r.Main, "git", "worktree", "add", "--no-track", "-b", u.Branch, path, base); err != nil {
		return err
	}

	var command []string
	setup := filepath.Join(r.Main, setupScript)
	if isExecutable(setup) {
		command = []string{"sh", "-c", setupThenShell, "sh", r.Main}
	}
	id, err := newSession(label, path, command...)
	if err != nil {
		err = fmt.Errorf("created %s, but not its Rex session (graft go %s creates one): %w", path, u.Slug, err)
		if command != nil {
			err = fmt.Errorf("%w\nsetup did not run; run it from the worktree: %s %s", err, setup, r.Main)
		}
		return err
	}
	show(label, id)
	printPath(path)
	return nil
}

func cmdGo(r Repo, input string) error {
	wt, err := r.selectWorktree(input)
	if err != nil || wt == nil {
		return err
	}
	// Without Rex, the path is still worth printing.
	label := filepath.Base(wt.Path)
	id, err := findSession(label)
	if err == nil && id == "" {
		id, err = newSession(label, wt.Path)
	}
	if err != nil {
		warn("couldn't open Rex session %s: %v", label, err)
	} else {
		show(label, id)
	}
	printPath(wt.Path)
	return nil
}

func cmdRm(r Repo, input string, force bool) error {
	wt, err := r.selectWorktree(input)
	if err != nil || wt == nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if within(realPath(cwd), realPath(wt.Path)) {
		return fmt.Errorf("the current directory is inside %s", wt.Path)
	}

	label := filepath.Base(wt.Path)
	id, err := findSession(label)
	if err != nil {
		if !force {
			return fmt.Errorf("looking up Rex session %s: %w; use --force to remove anyway", label, err)
		}
		warn("couldn't look up Rex session %s, leaving it: %v", label, err)
	}
	if id != "" && !force {
		busy, err := busyPanes(id)
		if err != nil {
			return fmt.Errorf("checking Rex session %s for running programs: %w", label, err)
		}
		if len(busy) > 0 {
			return fmt.Errorf("Rex session %s is running %s; use --force to remove anyway", label, strings.Join(busy, ", "))
		}
	}

	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	if err := visible(r.Main, "git", append(args, wt.Path)...); err != nil {
		return err
	}
	if id != "" {
		if err := killSession(id); err != nil {
			return fmt.Errorf("removed %s, but not its Rex session: %w", wt.Path, err)
		}
	}
	fmt.Printf("removed %s\n", wt.Path)
	return nil
}

func cmdLs(r Repo) error {
	wts, err := r.worktrees()
	if err != nil {
		return err
	}
	fmt.Print(listTable(wts))
	return nil
}

// listTable renders one line per worktree. Its first column is the slug,
// which the fzf picker reads back. If Rex can't be reached, the session
// column shows "?".
func listTable(wts []Worktree) string {
	sessions, err := rexSessions()
	if err != nil {
		warn("couldn't list Rex sessions: %v", err)
	}
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	for _, wt := range wts {
		session := "no session"
		switch {
		case err != nil:
			session = "?"
		case sessions[filepath.Base(wt.Path)] != "":
			session = "session"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", wt.Slug, wt.Branch, wt.status(), session)
	}
	tw.Flush() // writes to a bytes.Buffer, which can't fail
	return buf.String()
}

// selectWorktree resolves input to a managed worktree, or lets the user pick
// one with fzf when input is empty. It returns nil if the user cancels.
func (r Repo) selectWorktree(input string) (*Worktree, error) {
	wts, err := r.worktrees()
	if err != nil {
		return nil, err
	}
	slug := ""
	if input != "" {
		slug = parseName(input).Slug
	} else {
		if len(wts) == 0 {
			return nil, fmt.Errorf("no worktrees in %s", r.WorktreesDir())
		}
		choice, err := fzfPick(listTable(wts))
		if err != nil || choice == "" {
			return nil, err
		}
		slug = strings.Fields(choice)[0]
	}
	for i := range wts {
		if wts[i].Slug == slug {
			return &wts[i], nil
		}
	}
	return nil, fmt.Errorf("no worktree %s in %s", r.Label(slug), r.WorktreesDir())
}

// fzfPick returns the chosen line, or "" if the user cancelled.
func fzfPick(input string) (string, error) {
	cmd := exec.Command("fzf", "--no-sort", "--no-multi")
	cmd.Stdin = strings.NewReader(input)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		// fzf exits 1 when nothing matched and 130 when interrupted.
		if errors.As(err, &exitErr) && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 130) {
			return "", nil
		}
		return "", fmt.Errorf("fzf: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// show selects the session in the Rex app. Failing to show it isn't an error:
// the session exists and can be opened by hand.
func show(label, id string) {
	if err := showSession(id); err != nil {
		warn("Rex session %s is ready but couldn't be shown: %v", label, err)
		warn("hint: turn on Remote Control in Rex, or set REX_CLIENT to the app's client (see rex client ls)")
	}
}

// printPath prints the worktree path and copies it to the clipboard.
func printPath(path string) {
	fmt.Println(path)
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(path)
	if err := cmd.Run(); err != nil {
		warn("copying the path to the clipboard failed: %v", err)
	}
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
