// Command graft manages git worktrees for an agent-driven workflow and opens each one in a Rex session.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// version is set at build time with -ldflags "-X main.version=<tag>".
var version = "dev"

const usage = `usage:
  graft new <name> [--base <ref>]
  graft go [name]
  graft rm [name] [--force]
  graft ls
  graft --version`

var requiredTools = []string{"git", "rex", "fzf", "pbcopy"}

func main() {
	if err := run(os.Args[1:]); err != nil {
		var reported reportedError
		if !errors.As(err, &reported) {
			fmt.Fprintln(os.Stderr, "graft:", err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "--version":
		fmt.Println(version)
		return nil
	case "-h", "--help", "help":
		fmt.Println(usage)
		return nil
	}

	cmd, rest := args[0], args[1:]
	var flags map[string]bool
	maxPos, minPos := 1, 0
	switch cmd {
	case "new":
		flags, minPos = map[string]bool{"--base": true}, 1
	case "go":
	case "rm":
		flags = map[string]bool{"--force": false}
	case "ls":
		maxPos = 0
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
	pos, opts, err := parseArgs(rest, flags)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if len(pos) < minPos || len(pos) > maxPos {
		return errors.New(usage)
	}
	name := ""
	if len(pos) > 0 {
		name = pos[0]
	}

	if err := checkTools(); err != nil {
		return err
	}
	repo, err := resolveRepo("")
	if err != nil {
		return err
	}

	switch cmd {
	case "new":
		return cmdNew(repo, name, opts["--base"])
	case "go":
		return cmdGo(repo, name)
	case "rm":
		_, force := opts["--force"]
		return cmdRm(repo, name, force)
	default:
		return cmdLs(repo)
	}
}

// parseArgs separates positional arguments from flags. flags maps each accepted
// flag to whether it takes a value. Flags may appear anywhere; "--" ends them.
func parseArgs(args []string, flags map[string]bool) (pos []string, opts map[string]string, err error) {
	opts = map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(pos, args[i+1:]...), opts, nil
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}
		name, value, hasValue := strings.Cut(arg, "=")
		takesValue, ok := flags[name]
		switch {
		case !ok:
			return nil, nil, fmt.Errorf("unknown flag %s", name)
		case takesValue && !hasValue:
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("flag %s needs a value", name)
			}
			i++
			value = args[i]
		case !takesValue && hasValue:
			return nil, nil, fmt.Errorf("flag %s takes no value", name)
		}
		opts[name] = value
	}
	return pos, opts, nil
}

func checkTools() error {
	var missing []string
	for _, tool := range requiredTools {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, tool)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required tools: %s", strings.Join(missing, ", "))
	}
	return nil
}
