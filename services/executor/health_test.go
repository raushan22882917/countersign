package main

import (
	"strings"
	"testing"

	"countersign/packages/core"
)

func TestHealth(t *testing.T) {
	mac := func(disk, fw, lock, up string) core.Health {
		return macHealth(func(name string, args ...string) string {
			switch {
			case strings.HasSuffix(name, "sw_vers"):
				return "27.0"
			case strings.HasSuffix(name, "fdesetup"):
				return disk
			case strings.HasSuffix(name, "socketfilterfw"):
				return fw
			case strings.HasSuffix(name, "sysadminctl"):
				return lock
			}
			return up
		})
	}
	if h := mac("FileVault is On.", "Firewall is enabled. (State = 1)", "2026-12-31 sysadminctl[1] screenLock delay is immediate", "1"); h != (core.Health{System: "macOS 27.0", Disk: "on", Firewall: "on", ScreenLock: "on", Updates: "on"}) {
		t.Fatal(h)
	}
	if h := mac("FileVault is Off.", "Firewall is disabled. (State = 0)", "screenLock is off", "0"); h != (core.Health{System: "macOS 27.0", Disk: "off", Firewall: "off", ScreenLock: "off", Updates: "off"}) {
		t.Fatal(h)
	}
	if h := mac("Error", "", "denied", "does not exist"); h != (core.Health{System: "macOS 27.0", Disk: "unknown", Firewall: "unknown", ScreenLock: "unknown", Updates: "unknown"}) {
		t.Fatal("an unclear answer was guessed", h)
	}
	linux := func(types, active string, files map[string]string) core.Health {
		return linuxHealth(func(name string, args ...string) string {
			return map[string]string{"findmnt": "/dev/mapper/root", "lsblk": types, "systemctl": active}[name]
		}, func(p string) string { return files[p] })
	}
	if h := linux("lvm\ncrypt\npart\ndisk", "inactive", map[string]string{"/etc/os-release": "NAME=x\nPRETTY_NAME=\"Ubuntu 26.04 LTS\"\n", "/etc/ufw/ufw.conf": "# x\nENABLED=yes\n",
		"/etc/apt/apt.conf.d/20auto-upgrades": "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n"}); h != (core.Health{System: "Ubuntu 26.04 LTS", Disk: "on", Firewall: "on", ScreenLock: "unknown", Updates: "on"}) {
		t.Fatal(h)
	}
	if h := linux("part\ndisk", "inactive", map[string]string{"/etc/ufw/ufw.conf": "\nENABLED=no\n"}); h.Disk != "off" || h.Firewall != "off" || h.Updates != "unknown" {
		t.Fatal(h)
	}
}
