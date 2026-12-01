package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const branchPrefix = "robfz/"

// Repo is the main checkout of a git repository.
type Repo struct {
	Main string // absolute path of the main checkout
	Name string // basename of Main
}

// resolveRepo finds the main checkout of the repository containing dir (the
// current directory if empty), including from inside a linked worktree.
func resolveRepo(dir string) (Repo, error) {
	out, err := output(dir, "git", "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir", "--show-toplevel")
	lines := strings.Split(out, "\n")
	if err != nil || len(lines) != 3 {
		return Repo{}, errors.New("not inside a git repository")
	}
	gitDir, commonDir, toplevel := realPath(lines[0]), realPath(lines[1]), lines[2]

	var main string
	switch worktree, _ := output("", "git", "--git-dir="+commonDir, "config", "core.worktree"); {
	case gitDir == commonDir:
		// In the main checkout itself.
		main = toplevel
	case worktree != "":
		// A submodule's git dir records its checkout, relative to the git dir.
		if !filepath.IsAbs(worktree) {
			worktree = filepath.Join(commonDir, worktree)
		}
		main = worktree
	case filepath.Base(commonDir) == ".git":
		main = filepath.Dir(commonDir)
	default:
		// A separate git dir doesn't record where its main checkout is.
		return Repo{}, fmt.Errorf("can't find the main checkout of %s from a linked worktree; run graft from the main checkout", commonDir)
	}
	main = realPath(main)
	return Repo{Main: main, Name: filepath.Base(main)}, nil
}

// WorktreesDir is the sibling folder holding graft's worktrees.
func (r Repo) WorktreesDir() string {
	return filepath.Join(filepath.Dir(r.Main), r.Name+".worktrees")
}

// Label is the worktree's folder name, which doubles as its Rex session label.
func (r Repo) Label(slug string) string {
	return r.Name + "-" + slug
}

func (r Repo) Path(slug string) string {
	return filepath.Join(r.WorktreesDir(), r.Label(slug))
}

func (r Repo) git(args ...string) (string, error) {
	return output(r.Main, "git", args...)
}

func (r Repo) refExists(ref string) bool {
	_, err := r.git("show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// Unit is a user-supplied name mapped to its branch and folder slug.
type Unit struct {
	Branch string
	Slug   string
}

func parseName(input string) Unit {
	name := strings.TrimPrefix(input, branchPrefix)
	return Unit{
		Branch: branchPrefix + name,
		Slug:   strings.ReplaceAll(name, "/", "-"),
	}
}

func (r Repo) validateBranch(branch string) error {
	if _, err := r.git("check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid name: %s is not a valid branch name", branch)
	}
	return nil
}

// Worktree is a worktree under the repo's worktrees folder.
type Worktree struct {
	Slug   string
	Path   string
	Branch string // checked-out branch, or "(detached)"
}

// worktrees lists the worktrees graft manages; others are ignored.
func (r Repo) worktrees() ([]Worktree, error) {
	out, err := r.git("worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(out, r.WorktreesDir(), r.Name+"-"), nil
}

// parseWorktrees reads `git worktree list --porcelain` output and keeps the
// worktrees directly inside dir whose folder starts with prefix.
func parseWorktrees(porcelain, dir, prefix string) []Worktree {
	var result []Worktree
	for _, block := range strings.Split(porcelain, "\n\n") {
		var wt Worktree
		for _, line := range strings.Split(block, "\n") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				wt.Path = value
			case "branch":
				wt.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "detached":
				wt.Branch = "(detached)"
			}
		}
		folder := filepath.Base(wt.Path)
		if wt.Path == "" || filepath.Dir(wt.Path) != dir || !strings.HasPrefix(folder, prefix) || folder == prefix {
			continue
		}
		wt.Slug = strings.TrimPrefix(folder, prefix)
		result = append(result, wt)
	}
	return result
}

// status reports whether the worktree has uncommitted or untracked changes.
func (w Worktree) status() string {
	if _, err := os.Stat(w.Path); err != nil {
		return "missing"
	}
	out, err := output(w.Path, "git", "status", "--porcelain")
	switch {
	case err != nil:
		return "unknown"
	case out != "":
		return "dirty"
	default:
		return "clean"
	}
}

func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
