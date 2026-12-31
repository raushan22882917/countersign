package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"countersign/packages/core"
)

// readHealth asks this computer five questions about its protection. It reads no
// files of the user's, no list of programs and no name or address.
func readHealth(ctx context.Context) core.Health {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	say := func(name string, args ...string) string {
		b, _ := exec.CommandContext(ctx, name, args...).CombinedOutput()
		return strings.TrimSpace(string(b))
	}
	if runtime.GOOS == "darwin" {
		return macHealth(say)
	}
	return linuxHealth(say, func(p string) string { b, _ := os.ReadFile(p); return string(b) })
}

// answer picks on or off by what the system said, and never guesses.
func answer(text, on, off string) string {
	switch {
	case on != "" && strings.Contains(text, on):
		return "on"
	case off != "" && strings.Contains(text, off):
		return "off"
	}
	return "unknown"
}

type sayer func(name string, args ...string) string

func macHealth(say sayer) core.Health {
	h := core.Health{
		System:   "macOS " + say("/usr/bin/sw_vers", "-productVersion"),
		Disk:     answer(say("/usr/bin/fdesetup", "status"), "FileVault is On", "FileVault is Off"),
		Firewall: answer(say("/usr/libexec/ApplicationFirewall/socketfilterfw", "--getglobalstate"), "enabled", "disabled"),
	}
	lock := say("/usr/sbin/sysadminctl", "-screenLock", "status")
	h.ScreenLock = answer(lock, "screenLock delay is", "screenLock is off")
	h.Updates = "unknown"
	switch say("/usr/bin/defaults", "read", "/Library/Preferences/com.apple.SoftwareUpdate", "AutomaticallyInstallMacOSUpdates") {
	case "1":
		h.Updates = "on"
	case "0":
		h.Updates = "off"
	}
	return h
}

var prettyName = regexp.MustCompile(`(?m)^PRETTY_NAME="?([^"\n]+)`)

func linuxHealth(say sayer, read func(string) string) core.Health {
	h := core.Health{System: "Linux", Disk: "unknown", Firewall: "unknown", ScreenLock: "unknown", Updates: "unknown"}
	if m := prettyName.FindStringSubmatch(read("/etc/os-release")); m != nil {
		h.System = m[1]
	}
	if from := say("findmnt", "-nvo", "SOURCE", "/"); strings.HasPrefix(from, "/dev/") {
		if kinds := strings.Fields(say("lsblk", "-nslo", "TYPE", from)); len(kinds) > 0 {
			h.Disk = "off"
			for _, k := range kinds {
				if k == "crypt" {
					h.Disk = "on"
				}
			}
		}
	}
	if say("systemctl", "is-active", "firewalld") == "active" {
		h.Firewall = "on"
	} else {
		h.Firewall = answer(strings.ToLower(read("/etc/ufw/ufw.conf")), "\nenabled=yes", "\nenabled=no")
	}
	s := bufio.NewScanner(strings.NewReader(read("/etc/apt/apt.conf.d/20auto-upgrades")))
	for s.Scan() {
		if l := strings.TrimSpace(s.Text()); strings.HasPrefix(l, "APT::Periodic::Unattended-Upgrade ") {
			h.Updates = answer(l, `"1"`, `"0"`)
		}
	}
	return h
}

var notPlain = regexp.MustCompile(`[^A-Za-z0-9 ._()/-]`)

func (x *Executor) health(ctx context.Context) *core.Health {
	if !x.cfg.Health {
		return nil
	}
	if time.Since(x.healthAt) > 10*time.Minute {
		h := readHealth(ctx)
		if h.System = notPlain.ReplaceAllString(h.System, ""); len(h.System) > 60 {
			h.System = h.System[:60]
		}
		x.healthNow, x.healthAt = &h, time.Now()
	}
	return x.healthNow
}

// healthCommand shows what would be sent, and turns sending on or off.
func (h Home) healthCommand(ctx context.Context, args []string) error {
	c, err := loadConfig(h.config())
	if err != nil {
		return errors.New("this computer has not joined yet")
	}
	if len(args) == 0 {
		now := readHealth(ctx)
		fmt.Printf("System: %s\n", now.System)
		for _, q := range now.Checks() {
			fmt.Printf("%s: %s\n", q[0], q[1])
		}
		if c.Health {
			fmt.Println("\nThis is sent to your dashboard, and nothing else. Stop with: worlo-keys health off")
		} else {
			fmt.Println("\nNothing is sent. To show these five lines in your dashboard: worlo-keys health on")
		}
		return nil
	}
	if len(args) != 1 || args[0] != "on" && args[0] != "off" {
		return errors.New("use worlo-keys health, health on or health off")
	}
	if err := h.edit(ctx, func(c *Config) error { c.Health = args[0] == "on"; return nil }); err != nil {
		return err
	}
	if err := h.wait(ctx); err != nil {
		return fmt.Errorf("it is saved, but the dashboard does not show it yet: %w", err)
	}
	fmt.Println("Done. The dashboard shows the change.")
	return nil
}
