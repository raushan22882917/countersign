package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"countersign/packages/core"
)

// Home is where this program keeps everything on a user's own computer: the
// keys to their systems, its settings, its identity and who may approve. None of
// it is ever sent anywhere except a key to the system it belongs to.
type Home string

func openHome() (Home, error) {
	dir := os.Getenv("WORLO_KEYS_HOME")
	if dir == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(user, ".worlo-keys")
	}
	dir, err := filepath.Abs(dir)
	return Home(dir), err
}

func (h Home) path(p ...string) string { return filepath.Join(append([]string{string(h)}, p...)...) }
func (h Home) config() string          { return h.path("config.json") }
func (h Home) data() string            { return h.path("data") }
func (h Home) bin() string             { return h.path("bin", "worlo-keys") }

// make creates the folders so that only this user can open them.
func (h Home) make() error {
	for _, d := range []string{h.path(), h.data(), h.path("keys"), h.path("bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (h Home) save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(h.config(), append(b, '\n'))
}

// edit holds a lock while the settings change, so two commands cannot undo each other.
func (h Home) edit(ctx context.Context, f func(*Config) error) error {
	lock, err := os.OpenFile(h.path("config.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := takeLock(ctx, lock); err != nil {
		return err
	}
	c, err := loadConfig(h.config())
	if err != nil {
		return err
	}
	if err := f(&c); err != nil {
		return err
	}
	return h.save(c)
}

func (h Home) stamp() string {
	b, _ := os.ReadFile(h.config())
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// State is how a command learns whether the background program took over its change.
type State struct {
	Config string    `json:"config"`
	At     time.Time `json:"at"`
	Error  string    `json:"error,omitempty"`
}

func (h Home) report(stamp string, err error) {
	s := State{Config: stamp, At: time.Now()}
	if err != nil {
		s.Error = err.Error()
	}
	b, _ := json.Marshal(s)
	writeFile(h.path("data", "state.json"), b)
	// A computer that is often offline writes many lines.
	if i, err := os.Stat(h.path("data", "log.txt")); err == nil && i.Size() > 5<<20 {
		os.Truncate(h.path("data", "log.txt"), 0)
	}
}

func (h Home) state() (s State) {
	b, _ := os.ReadFile(h.path("data", "state.json"))
	json.Unmarshal(b, &s)
	return s
}

// wait returns once the background program has told the server about the current settings.
func (h Home) wait(ctx context.Context) error {
	want, until := h.stamp(), time.Now().Add(40*time.Second)
	for time.Now().Before(until) && ctx.Err() == nil {
		s := h.state()
		if s.Config == want && time.Since(s.At) < time.Minute {
			if s.Error == "" {
				return nil
			}
			return errors.New(s.Error)
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("the background program did not answer")
}

// run keeps working until it is stopped, and picks up changed settings by itself.
func (h Home) run(ctx context.Context) error {
	lock, err := os.OpenFile(h.path("data", "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("this computer has not joined yet. Create a code in the dashboard, under Connect")
	}
	defer lock.Close()
	// Two copies could each run the same approval, so there is only ever one.
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("Worlo is already running on this computer")
	}
	gate := newGate(h)
	defer gate.set(nil)
	for ctx.Err() == nil {
		stamp := h.stamp()
		cfg, err := loadConfig(h.config())
		var x *Executor
		if err == nil {
			x, err = NewExecutor(cfg, h.data())
		}
		if err != nil {
			slog.Error("not running", "err", err)
			h.report(stamp, err)
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
			}
			continue
		}
		x.stale = func() bool { return h.stamp() != stamp }
		x.gate = gate
		gate.set(cfg.Gate)
		x.greeted = func(err error) { h.report(stamp, err) }
		if err := x.Run(ctx); err != nil {
			return err
		}
	}
	return nil
}

func controlAddress(s string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(s, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" ||
		u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "localhost") {
		return "", errors.New("give the address of your Worlo dashboard, which starts with https://")
	}
	return u.String(), nil
}

func (h Home) join(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("join", flag.ExitOnError)
	address, code := f.String("url", "", "address of your Worlo dashboard"), f.String("code", "", "one-use code from the dashboard")
	beside, alone := f.Bool("with-agents", false, "coding agents also work on this computer"), f.Bool("no-service", false, "do not start in the background")
	f.Parse(args)
	control, err := controlAddress(*address)
	if err != nil {
		return err
	}
	if *code == "" {
		return errors.New("give the code from the dashboard with --code")
	}
	old, err := loadConfig(h.config())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && old.ControlURL != control {
		return fmt.Errorf("this computer already works with %s. Remove the folder %s first if you want to change that", old.ControlURL, h)
	}
	if user, _ := os.UserHomeDir(); !*beside && user != "" {
		if _, err := os.Stat(filepath.Join(user, ".countersign")); err == nil {
			fmt.Println("Coding agents are set up on this computer. An agent that runs as you can read your\nfiles, so it could read the keys you save here and go around approval. A computer\nwithout agents, or a separate user account for them, is safer.")
			if a, _ := ask("Type yes to use this computer anyway", false); a != "yes" {
				return errors.New("nothing was changed")
			}
		}
	}
	if err := h.make(); err != nil {
		return err
	}
	key, err := loadKey(h.data())
	if err != nil {
		return err
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	b, _ := json.Marshal(map[string]string{"code": *code, "public_key": pub, "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, core.JoinMessage(*code, pub)))})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, control+"/v1/executors/join", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return errors.New("the Worlo server could not be reached")
	}
	defer res.Body.Close()
	var out struct {
		Org, Error string
		Approver   core.Site
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil || res.StatusCode != http.StatusCreated {
		if out.Error == "" {
			out.Error = fmt.Sprintf("the server answered %d", res.StatusCode)
		}
		return errors.New(out.Error)
	}
	if old.Org != "" && old.Org != out.Org {
		return errors.New("the server now says it belongs to another organisation; nothing was changed")
	}
	old.ControlURL, old.Org, old.Approver = control, out.Org, out.Approver
	if old.Rules == nil {
		old.Rules = map[string]core.Rule{}
	}
	if old.Accounts == nil {
		old.Accounts = map[string]AccountCfg{}
	}
	if err := h.save(old); err != nil {
		return err
	}
	fmt.Printf("This computer has joined %s.\nApprovals are signed at %s.\nKeys you connect stay in %s and never go to Worlo's server.\n", control, out.Approver.Origin, short(h.path("keys")))
	if *alone {
		return nil
	}
	return h.install(ctx)
}

func short(p string) string {
	if user, err := os.UserHomeDir(); err == nil {
		if r, ok := strings.CutPrefix(p, user+"/"); ok {
			return "~/" + r
		}
	}
	return p
}

// install keeps a copy of this program and starts it now and at each login.
func (h Home) install(ctx context.Context) error {
	if _, err := os.Stat(h.config()); err != nil {
		return errors.New("this computer has not joined yet. Create a code in the dashboard, under Connect")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if self != h.bin() {
		b, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err := writeFile(h.bin(), b); err != nil {
			return err
		}
		if err := os.Chmod(h.bin(), 0o700); err != nil {
			return err
		}
	}
	os.Remove(h.path("data", "state.json"))
	if err := h.startService(ctx); err != nil {
		fmt.Printf("It could not be set to start by itself (%v).\nKeep this running in a terminal instead:\n  %s run\n", err, short(h.bin()))
		return nil
	}
	if err := h.wait(ctx); err != nil {
		return fmt.Errorf("it was started, but it is not connected: %w. Details are in %s", err, short(h.path("data", "log.txt")))
	}
	fmt.Println("Worlo is running in the background and starts again when you log in.")
	return nil
}

const label = "worlo.keys"

func (h Home) serviceFile() (string, error) {
	user, err := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(user, "Library", "LaunchAgents", label+".plist"), err
	}
	return filepath.Join(user, ".config", "systemd", "user", "worlo-keys.service"), err
}

func (h Home) startService(ctx context.Context) error {
	path, err := h.serviceFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		e := html.EscapeString
		text := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + label + `</string>
<key>ProgramArguments</key><array><string>` + e(h.bin()) + `</string><string>run</string></array>
<key>EnvironmentVariables</key><dict><key>WORLO_KEYS_HOME</key><string>` + e(h.path()) + `</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>10</integer>
<key>StandardErrorPath</key><string>` + e(h.path("data", "log.txt")) + `</string>
</dict></plist>
`
		if err := writeFile(path, []byte(text)); err != nil {
			return err
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		exec.CommandContext(ctx, "launchctl", "bootout", domain+"/"+label).Run()
		// The old copy needs a moment to leave before the new one may start.
		for range 20 {
			if err = exec.CommandContext(ctx, "launchctl", "bootstrap", domain, path).Run(); err == nil {
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return errors.New("macOS refused")
	}
	q := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(s) + `"`
	}
	text := "[Unit]\nDescription=Worlo, runs approved operations\n\n[Service]\nEnvironment=" + q("WORLO_KEYS_HOME="+h.path()) + "\nExecStart=" + q(h.bin()) + " run\nRestart=always\nRestartSec=10\n\n[Install]\nWantedBy=default.target\n"
	if err := writeFile(path, []byte(text)); err != nil {
		return err
	}
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "worlo-keys.service"}, {"restart", "worlo-keys.service"}} {
		if exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, a...)...).Run() != nil {
			return errors.New("systemd refused")
		}
	}
	return nil
}

// leave stops the background program. Keys are the user's, so they stay until the user deletes them.
func (h Home) leave(ctx context.Context) error {
	path, err := h.serviceFile()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		exec.CommandContext(ctx, "launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
	} else {
		exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", "worlo-keys.service").Run()
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Printf("Worlo no longer runs on this computer. Your keys are still in %s.\nDelete that folder and delete the keys at each provider when you no longer need them.\nThen remove this computer in the dashboard.\n", short(h.path()))
	return nil
}

func (h Home) list() error {
	c, err := loadConfig(h.config())
	if err != nil {
		return errors.New("this computer has not joined yet")
	}
	var names []string
	for n := range c.Accounts {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Println(n)
	}
	if c.SlackFile != "" {
		fmt.Println("slack")
	}
	if len(names) == 0 && c.SlackFile == "" {
		fmt.Println("Nothing is connected yet.")
	}
	if s := h.state(); s.Error != "" {
		fmt.Println("Problem:", s.Error)
	} else if time.Since(s.At) > 90*time.Second {
		fmt.Println("Worlo is not running on this computer now. Start it with: " + short(h.bin()) + " install")
	}
	return nil
}
