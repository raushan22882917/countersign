// Command executor runs on the customer's side. It holds the provider
// credentials and runs an operation only after checking the approvers'
// signatures against keys its own operator accepted.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"countersign/packages/catalog"
	"countersign/packages/core"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

const usage = `usage:
  executor run
  executor identity                                      print this executor's public key
  executor rules PROVIDER                                print sensible rules for a provider
  executor check ACCOUNT                                 test one connected account
  executor trust list
  executor trust add --fingerprint F --name N --groups G  accept an approver's key
  executor trust remove --fingerprint F

On your own computer the program is called worlo-keys. Your keys stay there:
  worlo-keys join --url https://DASHBOARD --code CODE         register this computer
  worlo-keys connect PROVIDER ...                             add a system, or slack
  worlo-keys list                                             what is connected
  worlo-keys remove NAME                                      disconnect one
  worlo-keys health [on|off]                                  show or share if this computer is protected
  worlo-keys gate                                             let bots use a key without having it
  worlo-keys install                                          start in the background again
  worlo-keys leave                                            stop on this computer`

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, path := os.Getenv("DATA_DIR"), os.Getenv("CONFIG_FILE")
	if len(os.Args) < 2 {
		return fmt.Errorf("%s", usage)
	}
	if dir == "" && path == "" {
		h, err := openHome()
		if err != nil {
			return err
		}
		dir, path = h.data(), h.config()
		switch os.Args[1] {
		case "join":
			return h.join(ctx, os.Args[2:])
		case "connect":
			return h.connect(ctx, os.Args[2:])
		case "list":
			return h.list()
		case "remove":
			return h.remove(ctx, os.Args[2:])
		case "install":
			return h.install(ctx)
		case "health":
			return h.healthCommand(ctx, os.Args[2:])
		case "gate":
			return h.gateCommand(ctx, os.Args[2:])
		case "leave":
			return h.leave(ctx)
		case "run":
			return h.run(ctx)
		}
		if _, err := os.Stat(path); err != nil && os.Args[1] != "rules" {
			return fmt.Errorf("this computer has not joined yet\n%s", usage)
		}
	} else if dir == "" || path == "" {
		return fmt.Errorf("set DATA_DIR and CONFIG_FILE\n%s", usage)
	}
	if os.Args[1] == "identity" {
		k, err := loadKey(dir)
		if err != nil {
			return err
		}
		x := Executor{key: k}
		fmt.Println(x.PublicKey())
		return nil
	}
	if os.Args[1] == "rules" && len(os.Args) == 3 {
		return printRules(os.Args[2])
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	x, err := NewExecutor(cfg, dir)
	if err != nil {
		return err
	}
	if os.Args[1] == "run" {
		return x.Run(ctx)
	}
	if os.Args[1] == "check" && len(os.Args) == 3 {
		p := x.providers[os.Args[2]]
		if p == nil {
			return fmt.Errorf("there is no account named %q", os.Args[2])
		}
		if c, ok := p.(interface{ Check(context.Context) error }); ok {
			return c.Check(ctx)
		}
		return nil
	}
	if os.Args[1] != "trust" || len(os.Args) < 3 {
		return fmt.Errorf("%s", usage)
	}
	f := flag.NewFlagSet("trust", flag.ExitOnError)
	fp, name, groups := f.String("fingerprint", "", ""), f.String("name", "", ""), f.String("groups", "", "")
	f.Parse(os.Args[3:])
	want := strings.ToLower(strings.Join(strings.Fields(*fp), ""))
	trust, err := loadTrust(dir)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(trust, func(k core.TrustedKey) bool {
		return core.KeyFingerprint(k.Person, k.CredentialID, k.PublicKey) == want
	})
	switch os.Args[2] {
	case "list":
		for _, k := range trust {
			fmt.Printf("%s  %s  groups=%s\n  %s\n", k.Name, k.Person, strings.Join(k.Groups, ","), core.KeyFingerprint(k.Person, k.CredentialID, k.PublicKey))
		}
		fmt.Printf("%d trusted key(s)\n", len(trust))
		return nil
	case "remove":
		if at < 0 {
			return fmt.Errorf("that key is not in the trusted list")
		}
		return saveTrust(dir, slices.Delete(trust, at, at+1))
	case "add":
		if len(want) != 64 || strings.Trim(want, "0123456789abcdef") != "" || *name == "" || *groups == "" {
			return fmt.Errorf("give the full 64-character fingerprint, --name and --groups")
		}
		if at >= 0 {
			return fmt.Errorf("that key is already trusted")
		}
		var k core.TrustedKey
		if err := x.call(ctx, "GET", "/v1/executor/keys/"+want, nil, &k); err != nil {
			return err
		}
		// The answer is only accepted if it hashes to what the approver's screen showed.
		if core.KeyFingerprint(k.Person, k.CredentialID, k.PublicKey) != want {
			return fmt.Errorf("the control server returned a different key; nothing was changed")
		}
		k.Name, k.Groups = *name, strings.Split(*groups, ",")
		if err := saveTrust(dir, append(trust, k)); err != nil {
			return err
		}
		fmt.Printf("%s can now approve as %s (%s)\n", k.Name, *groups, k.Person)
		return nil
	}
	return fmt.Errorf("%s", usage)
}

// printRules prints the rules a provider starts with.
func printRules(provider string) error {
	out := startRules(provider)
	if len(out) == 0 {
		return fmt.Errorf("unknown provider %q", provider)
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// startRules asks for two approvals for what cannot be undone and one for the rest.
func startRules(provider string) map[string]core.Rule {
	out := map[string]core.Rule{}
	for t, op := range catalog.All {
		if op.Provider == provider {
			n := int64(2)
			if op.Reversible {
				n = 1
			}
			out[t] = core.Rule{MinApprovals: n, Groups: []string{"approvers"}}
		}
	}
	return out
}
