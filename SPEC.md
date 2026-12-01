# graft

A personal CLI that owns the lifecycle of git worktrees for an agent-driven workflow. It creates, opens, lists and removes worktrees, and opens each one in a Rex session. It is independent of any editor or agent; Rex is only where worktrees get opened.

## Model

- **One worktree per work unit.** A work unit is usually a stack of PRs. Git refuses to update a branch checked out in another worktree, so a stack must live in a single worktree for restacking to work.
- The branch graft creates, `robfz/<name>`, is the bottom of the stack. Agents add and restack further branches inside the worktree; graft knows nothing about stacks.
- The folder therefore identifies the unit, not the currently checked-out branch.

## Repository resolution

- graft runs from anywhere inside a repo, including a linked worktree. It resolves the main checkout as:
  - the current checkout's top level, when git-dir and common-dir match (inside the main checkout);
  - otherwise the common dir's `core.worktree`, if set (submodules);
  - otherwise the parent of the common dir, if it is named `.git`.
- A linked worktree of a repo with a separate git dir records no main checkout; graft exits with an error there and works from the main checkout.
- Outside a git repo it exits with an error.
- `<repo>` is the basename of the main checkout's folder.

## Layout and naming

- Worktrees live in a sibling folder of the main checkout: `<parent>/<repo>.worktrees/<repo>-<slug>`.
  - Example: main checkout `~/dev/myrepo`, name `fix-login` → `~/dev/myrepo.worktrees/myrepo-fix-login`.
  - Sibling rather than nested, so that tools in the main checkout (test runners, tsc, eslint, editor watchers) never crawl worktrees, and lookups that walk up parent folders (Node's `node_modules`, `.envrc`, `.nvmrc`) never reach the main checkout.
- graft manages only worktrees under `<repo>.worktrees/`; other worktrees are ignored.
- **Input name → branch and folder:**
  - A leading `robfz/` is stripped, so `robfz/fix-login` and `fix-login` are the same name.
  - Branch: `robfz/<name>`. Slashes are allowed (`fix/login` → `robfz/fix/login`).
  - Slug: `<name>` with `/` replaced by `-` (`fix/login` → `fix-login`).
  - The branch is validated with `git check-ref-format --branch`. Invalid names are rejected, never rewritten. Anything that passes is also a safe folder name once `/` becomes `-`.
- Commands that take an existing name (`go`, `rm`) resolve it through the same mapping to a folder, so `fix/login` and `fix-login` both find `myrepo-fix-login`.

## Commands

### `graft new <name> [--base <ref>]`

1. Validate the name (see above).
2. `git fetch origin`. If the fetch fails, print a warning and continue with local refs.
3. Resolve the base: `--base <ref>` if given (validated with `git rev-parse --verify` in the current directory, so `HEAD` means the checkout graft runs from), otherwise `origin/HEAD`. If `origin/HEAD` doesn't exist, error with a hint to run `git remote set-head origin --auto`.
4. Refuse if any of these exist:
   - the target folder
   - local branch `robfz/<name>`
   - remote branch `origin/robfz/<name>`
   - a Rex session labeled with the folder name, since a second one would make lookup by label ambiguous

   Branches are always new; graft never adopts an existing one.
5. Create the `<repo>.worktrees/` folder if missing, then `git worktree add --no-track -b robfz/<name> <path> <base>`.
   - `--no-track` stops the new branch from tracking the base (e.g. `origin/main`), so a stray `git pull` or `git push` can't target the base branch.
6. Create the Rex session (see Rex). If `<main>/.worktree-setup` exists and is executable, the session first runs it, then drops into an interactive shell whether or not it succeeded.
7. Show the session in the Rex app.
8. Print the worktree path and copy it to the clipboard with `pbcopy`.

### `graft go [name]`

1. Without a name, pick a worktree with fzf (fed by `ls` output). Cancelling exits without doing anything.
2. If the worktree has no Rex session (Rex restarted, or the session was closed), create one as a plain shell. Setup is not rerun.
3. Show the session in the Rex app.
4. Print the worktree path and copy it to the clipboard with `pbcopy`.

A CLI can't change its parent shell's directory, so `go` switches by showing the Rex session.

### `graft rm [name] [--force]`

1. Without a name, pick a worktree with fzf.
2. Refuse if the current directory is inside the target worktree.
3. Refuse if any pane in the worktree's Rex session has something other than a shell in the foreground (e.g. an agent, even an idle one, or a program started with `exec`). A pane whose process can't be read counts as busy. Skipped if there is no session.
4. `git worktree remove <path>`. Git refuses on uncommitted or untracked changes, and graft relies on that check without reimplementing it.
5. Kill the Rex session if it exists.

Steps 2–4 run before anything is destroyed, so a refusal leaves both the worktree and the session untouched.

- `--force` skips the running-process check and passes `--force` to `git worktree remove`. It exists for deliberately abandoning work.
- `rm` never deletes branches. Every commit outlives the worktree; only uncommitted and gitignored files are lost. Deleting merged branches is general git hygiene and out of scope.
- Because branches are kept and `new` never adopts existing branches, a removed unit's name stays taken until its branch is deleted. `rm` is meant for units that are merged or abandoned.

### `graft ls`

One line per worktree under `<repo>.worktrees/`:
- name (the slug)
- the currently checked-out branch
- dirty or clean
- whether a Rex session exists

The same output feeds the fzf picker.

### `graft --version`

Prints the version embedded at build time from the release tag.

## Rex

graft drives the `rex` CLI. It installs nothing into Rex.

- **Label:** the session label is the folder name (`myrepo-fix-login`). The repo prefix keeps units with the same name in different repos apart.
- **Lookup:** by label, via `rex ls --json`. Rex exposes no session folder, and per-pane `pwd` changes as panes `cd`. Renaming a session in Rex breaks the link; `go` then creates a new session. Accepted limitation.
- **Create:** `rex new <label> -c <worktree path>`, with the setup-then-shell command for `new`:

  ```sh
  sh -c 'set -m; "$1/.worktree-setup" "$1"; exec "${SHELL:-/bin/sh}" -l' sh <main checkout>
  ```

  `set -m` runs the setup in its own process group, so it is the pane's foreground process (`rm` sees it running) and Ctrl-C stops only the setup. The shell starts whether or not setup succeeded.
- **Show:** `rex -C <client> do session.select session_id=<id>`. The client is `REX_CLIENT` if set, otherwise the only connected client of kind `app`. Showing requires Remote Control to be on. It switches the app to the session but doesn't bring the app to the front. If it can't show the session (no app client, more than one, or Remote Control off), graft prints the label and a hint and still exits 0; the session exists.
- **Running-process check:** each terminal pane (`rex block ls -s <session> --json`, creator `com.superlogical.terminal`) is queried with `rex block call -s <session> -b <block> process`, which returns the foreground process and its ancestors. A plain Rex pane runs its shell under `/usr/bin/login`. A pane runs only its shell when the foreground process is a known shell with no ancestors besides login.
- **Kill:** `rex kill <session>`, only as the last step of `rm`.
- **Unreachable:** if `rex` fails, `ls` and the picker show `?` for the session, `go` warns and still prints the path, and `rm` refuses unless `--force`, in which case it removes the worktree and leaves the session. `new` fails before creating anything.

## Setup script

- An optional executable `.worktree-setup` in the main checkout's root, per repo. It makes a fresh worktree usable: installing dependencies, copying untracked files like `.env` from the main checkout, and similar.
- It runs from the new worktree's root, with the main checkout's absolute path as `$1`. Example:

  ```sh
  #!/bin/sh
  cp "$1/.env" .env
  npm ci
  ```

- It runs in the Rex session, so `new` returns immediately and its output is visible where the work happens. graft does not know whether it succeeded.
- It can't set environment variables in the session's shell, only write files (`.env`, `.envrc`).
- It is untracked. Add `.worktree-setup` to the global gitignore (`~/.config/git/ignore`) once, or commit it in repos where it should be shared.

## Dependencies

- Required at runtime: `git`, `rex`, `fzf`, `pbcopy`. Checked at startup; missing tools are named in the error.
- JSON from `rex` is parsed in Go; no `jq`.

## Implementation and distribution

- Go, in `~/dev/graft`, published as `github.com/robfz/graft` (public).
- Target: darwin/arm64 only.
- Release: pushing a `v*` tag triggers a plain GitHub Actions workflow (no GoReleaser). It runs `go vet` and `go test`, builds `graft` with the tag embedded via `-ldflags "-X main.version=<tag>"`, and runs `gh release create <tag> graft`. Tags are created by hand.
- Install and update (the same command for both) with `install.sh`, which downloads the latest release asset into `~/.local/bin`:

  ```sh
  curl -fsSL https://raw.githubusercontent.com/robfz/graft/main/install.sh | sh
  ```

- No self-update command.
