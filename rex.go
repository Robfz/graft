package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	terminalCreator = "com.superlogical.terminal"
	// Rex starts a plain shell pane under login(1). It is not something the
	// user ran, so it doesn't count when deciding whether a pane is busy.
	loginPath = "/usr/bin/login"
)

// shells are the programs that count as a pane's idle shell. A program the user
// started with exec also has no ancestors besides login(1), so the process
// tree alone can't tell it apart from the shell.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true,
	"ksh": true, "csh": true, "tcsh": true, "nu": true,
}

func rexJSON(v any, args ...string) error {
	out, err := output("", "rex", args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("parsing rex %s output: %w", args[0], err)
	}
	return nil
}

type rexSession struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// rexSessions maps session labels to IDs.
func rexSessions() (map[string]string, error) {
	var resp struct {
		Sessions []rexSession `json:"sessions"`
	}
	if err := rexJSON(&resp, "ls", "--json"); err != nil {
		return nil, err
	}
	byLabel := map[string]string{}
	for _, s := range resp.Sessions {
		if _, dup := byLabel[s.Label]; !dup {
			byLabel[s.Label] = s.ID
		}
	}
	return byLabel, nil
}

// findSession returns the ID of the session with the given label, or "".
func findSession(label string) (string, error) {
	sessions, err := rexSessions()
	if err != nil {
		return "", err
	}
	return sessions[label], nil
}

// newSession creates a session whose first pane starts in dir and runs
// command, or a shell if command is empty.
func newSession(label, dir string, command ...string) (string, error) {
	args := []string{"new", label, "-c", dir, "--json"}
	if len(command) > 0 {
		args = append(append(args, "--"), command...)
	}
	var resp rexSession
	if err := rexJSON(&resp, args...); err != nil {
		return "", err
	}
	return resp.ID, nil
}

func killSession(id string) error {
	_, err := output("", "rex", "kill", id)
	return err
}

// showSession selects the session in the Rex app. It switches the app's
// session; it doesn't bring the app to the front.
func showSession(id string) error {
	client := os.Getenv("REX_CLIENT")
	if client == "" {
		var resp struct {
			Clients []rexClient `json:"clients"`
		}
		if err := rexJSON(&resp, "client", "ls", "--json"); err != nil {
			return err
		}
		var err error
		if client, err = pickAppClient(resp.Clients); err != nil {
			return err
		}
	}
	_, err := output("", "rex", "-C", client, "do", "session.select", "session_id="+id)
	return err
}

type rexClient struct {
	ID   string `json:"client_id"`
	Info struct {
		Kind string `json:"kind"`
	} `json:"info"`
	State string `json:"connection_state"`
}

func pickAppClient(clients []rexClient) (string, error) {
	var apps []string
	for _, c := range clients {
		if c.Info.Kind == "app" && c.State == "connected" {
			apps = append(apps, c.ID)
		}
	}
	switch len(apps) {
	case 0:
		return "", errors.New("no Rex app is connected")
	case 1:
		return apps[0], nil
	default:
		return "", fmt.Errorf("%d Rex apps are connected", len(apps))
	}
}

type process struct {
	Pid  int    `json:"pid"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// paneProcess is the result of a terminal block's "process" method.
// Ancestors run from the foreground process's parent up to the pane's child.
type paneProcess struct {
	Foreground *process  `json:"foreground"`
	Ancestors  []process `json:"ancestors"`
}

// runsOnlyShell reports whether nothing but the pane's shell is in the
// foreground: the foreground process is a shell with no ancestors besides
// login(1). Without a foreground process the pane's state is unknown, so it
// counts as busy.
func (p paneProcess) runsOnlyShell() bool {
	if p.Foreground == nil || !shells[p.Foreground.Name] {
		return false
	}
	ancestors := p.Ancestors
	if n := len(ancestors); n > 0 && ancestors[n-1].Path == loginPath {
		ancestors = ancestors[:n-1]
	}
	return len(ancestors) == 0
}

// busyPanes returns the foreground program of every terminal pane in the
// session that is running something other than its shell. A session with no
// recognizable terminal pane is an error rather than idle, so a change in
// Rex's output can't silently pass the check.
func busyPanes(sessionID string) ([]string, error) {
	var resp struct {
		Blocks []struct {
			ID      string `json:"block_id"`
			Creator string `json:"creator_name"`
		} `json:"blocks"`
	}
	if err := rexJSON(&resp, "block", "ls", "-s", sessionID, "--json"); err != nil {
		return nil, err
	}
	var busy []string
	terminals := 0
	for _, b := range resp.Blocks {
		if b.Creator != terminalCreator {
			continue
		}
		terminals++
		var p paneProcess
		if err := rexJSON(&p, "block", "call", "-s", sessionID, "-b", b.ID, "process"); err != nil {
			return nil, err
		}
		switch {
		case p.Foreground == nil:
			busy = append(busy, "an unknown process")
		case !p.runsOnlyShell():
			busy = append(busy, p.Foreground.Name)
		}
	}
	if terminals == 0 {
		return nil, errors.New("found no terminal panes")
	}
	return busy, nil
}
