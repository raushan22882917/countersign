package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/term"
)

// settings hold tokens that can only ask for operations. No token here can
// approve or run one.
type settings struct {
	URL    string              `json:"url"`
	Token  string              `json:"token,omitempty"`
	Tokens map[string]string   `json:"tokens,omitempty"` // by agent
	Renew  map[string]*renewal `json:"renew,omitempty"`
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}
func stateDir() string   { return filepath.Join(home(), ".countersign") }
func backupDir() string  { return filepath.Join(stateDir(), "backups") }
func configFile() string { return filepath.Join(stateDir(), "config.json") }

func loadSettings() (s settings) {
	if b, err := os.ReadFile(configFile()); err == nil {
		json.Unmarshal(b, &s)
	}
	return
}

func credentials(agent string) (base, tok string) {
	s := loadSettings()
	base, tok = s.URL, s.Token
	if t := s.Tokens[tokenName(agent)]; t != "" {
		tok = t
	}
	// Both or neither, so a saved token is never sent to another address.
	if u, t := os.Getenv("COUNTERSIGN_URL"), os.Getenv("COUNTERSIGN_TOKEN"); u != "" || t != "" {
		base, tok = u, t
	}
	return
}

func checkURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || strings.Trim(u.Path, "/") != "" {
		return "", errors.New("give the dashboard address, such as https://control.example.com")
	}
	if h := u.Hostname(); u.Scheme != "https" && !(u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1")) {
		return "", errors.New("the address must start with https://")
	}
	return u.Scheme + "://" + u.Host, nil
}

func setup(args []string, install bool) error {
	if runtime.GOOS == "windows" {
		return errors.New("setup supports macOS and Linux; on Windows, run your agents in WSL")
	}
	var names []string
	addr, code, dry, yes, newToken := "", "", false, false, false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dry-run":
			dry = true
		case "--yes":
			yes = true
		case "--new-token":
			newToken = true
		case "--url":
			if i++; i == len(args) {
				return errors.New("--url needs an address")
			}
			addr = args[i]
		case "--code":
			if i++; i == len(args) {
				return errors.New("--code needs the code from the dashboard")
			}
			code = args[i]
		default:
			if !slices.ContainsFunc(agents, func(a agent) bool { return a.name == args[i] }) {
				return fmt.Errorf("unknown agent %q; known agents: %s", args[i], known())
			}
			names = append(names, args[i])
		}
	}
	p := paths{home(), filepath.Join(stateDir(), "bin", "countersign")}
	var chosen []agent
	for _, a := range agents {
		if slices.Contains(names, a.name) || len(names) == 0 && a.found(p) {
			chosen = append(chosen, a)
		}
	}
	if len(chosen) == 0 {
		return errors.New("no coding agent was found; name one: " + known())
	}

	in := bufio.NewReader(os.Stdin)
	s := loadSettings()
	if install && !dry {
		if addr == "" {
			addr = s.URL
		}
		if addr == "" {
			return errors.New("add --url with the address of your dashboard")
		}
		var err error
		if addr, err = checkURL(addr); err != nil {
			return err
		}
		if s.URL != "" && s.URL != addr {
			s.Token, s.Tokens, s.Renew = "", nil, nil // tokens belong to one server
		}
		s.URL = addr
		if code != "" {
			// Looked for first, so a mistake in a settings file does not use up the code.
			for _, a := range chosen {
				for _, f := range a.files(p) {
					if _, err := f.plan(true); err != nil {
						return fmt.Errorf("%s: %w. Nothing was changed, and the code still works", a.title, err)
					}
				}
			}
			own := []string{}
			for _, a := range chosen {
				own = append(own, a.name)
			}
			if len(names) == 0 {
				own = append(own, "cli")
			}
			if !yes {
				fmt.Printf("Each of these gets a key of its own: %s. Continue? [y/N] ", strings.Join(own, ", "))
				line, _ := in.ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
					return errors.New("nothing was changed")
				}
			}
			if err := s.separate(code, own); err != nil {
				return fmt.Errorf("nothing was changed: %w", err)
			}
			if len(names) == 0 {
				s.Token = "" // nothing uses the shared one any more
			}
			if err := writeFile(configFile(), []byte(pretty(s)), 0o600); err != nil {
				return err
			}
			fmt.Println("Each agent now has its own key.")
		} else if newToken || s.Token == "" && !slices.ContainsFunc(chosen, func(a agent) bool { return s.Tokens[a.name] != "" }) {
			tok, err := askToken(in)
			if err != nil {
				return err
			}
			if len(names) > 0 {
				if s.Tokens == nil {
					s.Tokens = map[string]string{}
				}
				for _, n := range names {
					s.Tokens[n] = tok
					delete(s.Renew, n) // a token pasted by hand cannot renew itself
				}
			} else {
				s.Token = tok
			}
			os.Setenv("COUNTERSIGN_URL", s.URL)
			os.Setenv("COUNTERSIGN_TOKEN", tok)
			if _, err := call("GET", "/v1/catalog", nil); err != nil {
				return fmt.Errorf("the token was not accepted and nothing was changed: %w", err)
			}
		}
	}

	var todo []change
	var claudeStep bool
	var problems []string
	for _, a := range chosen {
		fmt.Println(a.title)
		n := 0
		for _, f := range a.files(p) {
			c, err := f.plan(install)
			if err != nil {
				problems = append(problems, a.title+": "+err.Error())
				continue
			}
			if c.needed() {
				verb := "change"
				if !c.exists {
					verb = "create"
				} else if c.after == nil {
					verb = "delete"
				}
				fmt.Printf("  %s %s\n", verb, short(c.path))
				todo = append(todo, c)
				n++
			}
		}
		if a.claudeTools && claudeHasTools(p) != install {
			fmt.Printf("  run    claude %s\n", strings.Join(claudeArgs(p, install), " "))
			claudeStep = true
			n++
		}
		if n == 0 {
			fmt.Println("  nothing to change")
		}
	}
	for _, x := range problems {
		fmt.Fprintln(os.Stderr, "problem:", x)
	}
	failed := func() error {
		if len(problems) > 0 {
			return errors.New("some agents were not fully handled")
		}
		return nil
	}
	if dry {
		fmt.Println("\nDry run: nothing was changed.")
		return failed()
	}
	if !yes && (len(todo) > 0 || claudeStep) {
		fmt.Print("\nMake these changes? A copy of each file is kept in ~/.countersign/backups. [y/N] ")
		line, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return errors.New("nothing was changed")
		}
	}
	if install {
		if err := installSelf(p.bin); err != nil {
			return err
		}
		if err := writeFile(configFile(), []byte(pretty(s)), 0o600); err != nil {
			return err
		}
	}
	for _, c := range todo {
		if err := c.apply(); err != nil {
			return err
		}
	}
	if claudeStep {
		if out, err := exec.Command("claude", claudeArgs(p, install)...).CombinedOutput(); err != nil {
			problems = append(problems, "Claude Code tools")
			fmt.Fprintf(os.Stderr, "problem: claude mcp: %s\n", strings.TrimSpace(string(out)))
		}
	}
	if !install {
		fmt.Println("\nRemoved. Your token stays in ~/.countersign/config.json until you delete that folder.")
		return failed()
	}
	fmt.Println("\nDone. Restart any agent that is already open.")
	for _, a := range chosen {
		if len(problems) == 0 {
			report(a.name)
		}
		if a.note != "" {
			fmt.Printf("%s: %s\n", a.title, a.note)
		}
	}
	return failed()
}

func known() string {
	var n []string
	for _, a := range agents {
		n = append(n, a.name)
	}
	return strings.Join(n, ", ")
}

func short(p string) string {
	if r, ok := strings.CutPrefix(p, home()+"/"); ok {
		return "~/" + r
	}
	return p
}

func askToken(in *bufio.Reader) (string, error) {
	if t := os.Getenv("COUNTERSIGN_TOKEN"); t != "" {
		return t, nil
	}
	var t string
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		fmt.Print("Paste the agent token from the dashboard (it stays hidden): ")
		b, err := term.ReadPassword(fd)
		fmt.Println()
		if err != nil {
			return "", err
		}
		t = string(b)
	} else {
		t, _ = in.ReadString('\n')
	}
	if t = strings.TrimSpace(t); t == "" || strings.ContainsAny(t, " \t\r\n") {
		return "", errors.New("no token was given, so nothing was changed")
	}
	return t, nil
}

// The claude command owns ~/.claude.json and rewrites it often, so ask it to
// make the change instead of editing the file underneath it.
func claudeArgs(p paths, install bool) []string {
	if install {
		return []string{"mcp", "add", "--scope", "user", "countersign", "--", p.bin, "mcp", "--agent", "claude"}
	}
	return []string{"mcp", "remove", "--scope", "user", "countersign"}
}

func claudeHasTools(p paths) bool {
	f := filepath.Join(p.home, ".claude.json")
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		f = filepath.Join(d, ".claude.json")
	}
	var c struct {
		MCP map[string]any `json:"mcpServers"`
	}
	b, _ := os.ReadFile(f)
	json.Unmarshal(b, &c)
	return c.MCP["countersign"] != nil
}

// Hooks need a path that does not move, so keep a copy in ~/.countersign/bin.
func installSelf(dst string) error {
	src, err := os.Executable()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, b) {
		return nil
	}
	return writeFile(dst, b, 0o755)
}

// report tells the dashboard that this agent is set up. Failure does not matter.
func report(name string) {
	agentName = name
	call("GET", "/v1/catalog", nil)
}

func check(w io.Writer) error {
	p := paths{home(), filepath.Join(stateDir(), "bin", "countersign")}
	bad := false
	for _, a := range agents {
		if !a.found(p) {
			continue
		}
		state := "ready"
		for _, f := range a.files(p) {
			if c, err := f.plan(true); err != nil || c.needed() {
				state = "not set up; run `countersign setup " + a.name + "`"
			}
		}
		if a.claudeTools && !claudeHasTools(p) {
			state = "not set up; run `countersign setup " + a.name + "`"
		}
		if state == "ready" {
			if err := tryHook(p.bin, a.name); err != nil {
				state = err.Error()
			}
		}
		fmt.Fprintf(w, "%-24s %s\n", a.title, state)
		if state != "ready" {
			bad = true
			continue
		}
		fmt.Fprintf(w, "%-24s if the hook itself breaks, this agent %s\n", "", a.ifHookFails)
		if a.note != "" {
			fmt.Fprintf(w, "%-24s %s\n", "", a.note)
		}
		agentName = a.name
		if _, err := call("GET", "/v1/catalog", nil); err != nil {
			fmt.Fprintf(w, "%-24s its key: %v\n", "", err)
			bad = true
		}
	}
	agentName = ""
	if _, err := call("GET", "/v1/catalog", nil); err != nil {
		return fmt.Errorf("the server check failed: %w", err)
	}
	fmt.Fprintln(w, "Server                   reachable, token accepted")
	if bad {
		return errors.New("some agents are not ready")
	}
	return nil
}

// tryHook runs the installed hook with a protected and an ordinary command. It
// proves the hook answers, not that the agent has loaded it.
func tryHook(bin, agent string) error {
	run := func(cmd string) (string, int) {
		c := exec.Command(bin, "hook", "--agent", agent)
		b, _ := json.Marshal(obj{"tool_name": "Bash", "tool_input": obj{"command": cmd}})
		c.Stdin = bytes.NewReader(b)
		out, _ := c.CombinedOutput()
		if c.ProcessState == nil {
			return "", -1
		}
		return string(out), c.ProcessState.ExitCode()
	}
	if out, code := run("terraform destroy"); code != 2 && !(code == 0 && strings.Contains(out, "Blocked by Worlo")) {
		return errors.New("the hook did not block a protected command")
	}
	if out, code := run("ls"); code != 0 || strings.Contains(out, "Blocked") {
		return errors.New("the hook blocked an ordinary command")
	}
	return nil
}
