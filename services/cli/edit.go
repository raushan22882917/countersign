package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/tailscale/hujson"
)

func pretty(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	e.Encode(v)
	return b.String()
}

func quote(s string) string { return strings.TrimSpace(pretty(s)) }

func shellQuote(s string) string {
	if regexp.MustCompile(`^[A-Za-z0-9_/.@%+=:,-]+$`).MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// change is one planned file write. after is nil when the file is to be deleted.
type change struct {
	path          string
	before, after []byte
	exists        bool
}

func (c change) needed() bool {
	return c.exists != (c.after != nil) || !bytes.Equal(c.before, c.after)
}

// plan works out the new content without writing anything. Other settings,
// comments and layout in the file are kept.
func (f file) plan(install bool) (change, error) {
	c := change{path: f.path}
	b, err := os.ReadFile(f.path)
	if err != nil && !os.IsNotExist(err) {
		return c, err
	}
	c.exists, c.before = err == nil, b
	err = nil
	switch {
	case f.whole != "":
		if install {
			c.after = []byte(f.whole)
		}
	case f.table != "":
		c.after, err = editTOML(b, f.table, install)
	default:
		c.after, err = editJSON(b, f.set, install)
	}
	if !install && !c.exists {
		c.after = nil
	}
	if err != nil {
		return c, fmt.Errorf("%s was left alone: %w", f.path, err)
	}
	return c, nil
}

func pointer(at []string) string {
	s := ""
	for _, k := range at {
		s += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(k)
	}
	return s
}

func lookup(root any, at []string) (any, bool) {
	for _, k := range at {
		m, ok := root.(map[string]any)
		if !ok {
			return nil, false
		}
		if root, ok = m[k]; !ok {
			return nil, false
		}
	}
	return root, true
}

func normal(v any) (out any) {
	b, _ := json.Marshal(v)
	json.Unmarshal(b, &out)
	return
}

func editJSON(b []byte, set []setting, install bool) ([]byte, error) {
	fresh := len(bytes.TrimSpace(b)) == 0
	if fresh {
		b = []byte("{}")
	}
	doc, err := hujson.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("it is not valid JSON (%v)", err)
	}
	read := func() (root any) {
		d := doc.Clone()
		d.Standardize()
		json.Unmarshal(d.Pack(), &root)
		return
	}
	patch := func(op string, path string, v any) error {
		o := obj{"op": op, "path": path}
		if op == "add" {
			o["value"] = v
		}
		p, _ := json.Marshal([]any{o})
		return doc.Patch(p)
	}
	if _, ok := read().(map[string]any); !ok {
		return nil, fmt.Errorf("it does not hold a JSON object")
	}
	for _, s := range set {
		cur, have := lookup(read(), s.at)
		if s.list {
			items, isList := cur.([]any)
			if have && !isList {
				return nil, fmt.Errorf("%s is not a list", strings.Join(s.at, "."))
			}
			same := 0
			for _, it := range items {
				if mine(it) {
					same++
				}
			}
			if install && same == 1 && contains(items, normal(s.value)) {
				continue
			}
			// Take out our own entries, last first, and leave everyone else's.
			for i := len(items) - 1; i >= 0; i-- {
				at := pointer(s.at) + fmt.Sprintf("/%d", i)
				group, _ := items[i].(map[string]any)
				inner, _ := group["hooks"].([]any)
				ours := 0
				for j := len(inner) - 1; j >= 0; j-- {
					if mine(inner[j]) {
						ours++
					}
				}
				switch {
				case !mine(items[i]):
				case ours == len(inner):
					err = patch("remove", at, nil)
				default:
					for j := len(inner) - 1; j >= 0 && err == nil; j-- {
						if mine(inner[j]) {
							err = patch("remove", fmt.Sprintf("%s/hooks/%d", at, j), nil)
						}
					}
				}
				if err != nil {
					return nil, err
				}
			}
			if !install {
				// A list that only we used goes too.
				if left, _ := lookup(read(), s.at); same > 0 && len(left.([]any)) == 0 {
					if err := patch("remove", pointer(s.at), nil); err != nil {
						return nil, err
					}
				}
				continue
			}
			if !have {
				if err := parents(read, patch, s.at); err != nil {
					return nil, err
				}
				if err := patch("add", pointer(s.at), []any{}); err != nil {
					return nil, err
				}
			}
			if err := patch("add", pointer(s.at)+"/-", s.value); err != nil {
				return nil, err
			}
			continue
		}
		if len(s.at) == 1 && s.at[0] == "version" { // set once, never overwritten or removed
			if have || !install {
				continue
			}
		}
		switch {
		case install && have && reflect.DeepEqual(cur, normal(s.value)):
		case install:
			if err := parents(read, patch, s.at); err != nil {
				return nil, err
			}
			err = patch("add", pointer(s.at), s.value)
		case have:
			err = patch("remove", pointer(s.at), nil)
		}
		if err != nil {
			return nil, err
		}
	}
	if fresh {
		return []byte(pretty(read())), nil
	}
	return doc.Pack(), nil
}

func parents(read func() any, patch func(string, string, any) error, at []string) error {
	for i := 1; i < len(at); i++ {
		v, ok := lookup(read(), at[:i])
		if !ok {
			if err := patch("add", pointer(at[:i]), obj{}); err != nil {
				return err
			}
		} else if _, isObj := v.(map[string]any); !isObj {
			return fmt.Errorf("%s is not an object", strings.Join(at[:i], "."))
		}
	}
	return nil
}

var ourHook = regexp.MustCompile(`/bin/countersign'? hook --agent `)

func mine(v any) bool { return ourHook.MatchString(pretty(v)) }

func contains(list []any, v any) bool {
	for _, x := range list {
		if reflect.DeepEqual(x, v) {
			return true
		}
	}
	return false
}

var (
	ourTable    = regexp.MustCompile(`^\s*\[\s*mcp_servers\s*\.\s*"?countersign"?\s*[\].]`)
	inlineTable = regexp.MustCompile(`(?m)^\s*mcp_servers\s*(=|\.)`)
)

func editTOML(b []byte, body string, install bool) ([]byte, error) {
	if install && inlineTable.Match(b) {
		return nil, fmt.Errorf("mcp_servers is written in a form this tool cannot edit safely")
	}
	const head = "[mcp_servers.countersign]\n"
	s := string(b)
	if install && strings.Contains("\n"+s, "\n"+head+body) {
		return b, nil
	}
	var keep []string
	skip := false
	for _, line := range strings.SplitAfter(s, "\n") {
		t := strings.TrimSpace(line)
		if ourTable.MatchString(line) {
			skip = true
			continue
		}
		if t == "" || t[0] == '[' && !strings.HasPrefix(t, "[\"") || t[0] == '#' {
			skip = false
		}
		if !skip {
			keep = append(keep, line)
		}
	}
	s = strings.Join(keep, "")
	if !install {
		if len(keep) == len(strings.SplitAfter(string(b), "\n")) {
			return b, nil
		}
		return []byte(strings.TrimRight(s, "\n") + "\n"), nil
	}
	if s = strings.TrimRight(s, "\n"); s != "" {
		s += "\n\n"
	}
	return []byte(s + head + body), nil
}

// apply writes through a temporary file, follows links, keeps the file's mode
// and leaves a dated copy of whatever was there.
func (c change) apply() error {
	path := c.path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	now, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if (err == nil) != c.exists || !bytes.Equal(now, c.before) {
		return fmt.Errorf("%s changed while this was running; run the command again", c.path)
	}
	mode := fs.FileMode(0o600)
	if c.exists {
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
		if err := writeFile(backupDir()+"/"+time.Now().Format("20060102-150405.000")+"-"+strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "_"), c.before, 0o600); err != nil {
			return err
		}
	}
	if c.after == nil {
		return os.Remove(path)
	}
	return writeFile(path, c.after, mode)
}

func writeFile(path string, b []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(path), ".countersign-*")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	if _, err = t.Write(b); err == nil {
		err = t.Chmod(mode)
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(t.Name(), path)
}
