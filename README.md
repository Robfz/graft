# graft

A personal CLI for git worktrees in an agent-driven workflow. Each unit of work gets its own worktree, branch `robfz/<name>`, and [Rex](https://www.superlogical.com/rex) session. See [SPEC.md](SPEC.md) for the full behavior.

macOS on Apple silicon only. Requires `git`, `rex`, `fzf` and `pbcopy`.

## Install and update

```sh
gh release download -R robfz/graft -p graft -D ~/.local/bin --clobber && chmod +x ~/.local/bin/graft
```

## Usage

```sh
graft new fix-login              # branch robfz/fix-login from origin/HEAD, worktree ../<repo>.worktrees/<repo>-fix-login
graft new fix/login --base main  # branch robfz/fix/login from main
graft go [name]                  # show the worktree's Rex session; fzf picker without a name
graft ls                         # name, branch, dirty/clean, session
graft rm [name] [--force]        # remove the worktree and its session; keeps the branch
```

`new` and `go` print the worktree path and copy it to the clipboard. `rm` refuses while a pane in the session runs anything but its shell, or while the worktree has uncommitted or untracked changes; `--force` overrides both.

Showing a session in the Rex app needs Remote Control turned on in Rex. With more than one Rex app connected, set `REX_CLIENT` to the one to use (`rex client ls`).

## Setup script

If the main checkout has an executable `.worktree-setup`, `new` runs it in the new session from the worktree's root, with the main checkout's path as `$1`, then leaves an interactive shell open:

```sh
#!/bin/sh
cp "$1/.env" .env
npm ci
```

Keep it out of git by adding `.worktree-setup` to `~/.config/git/ignore`, or commit it where it should be shared.

## Release

Push a `v*` tag; the release workflow tests, builds and publishes the `graft` binary.

```sh
git tag v0.1.0 && git push origin v0.1.0
```
