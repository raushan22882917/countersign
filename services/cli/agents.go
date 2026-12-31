package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type agent struct {
	name, title string
	bins, dirs  []string
	ifHookFails string // what the agent does when the hook itself breaks
	note        string // a step only the person can do
	files       func(p paths) []file
	claudeTools bool // the tools are registered with the claude command
}

type paths struct{ home, bin string }

func (p paths) under(env, def string, rest ...string) string {
	base := os.Getenv(env)
	if env == "" || base == "" {
		base = filepath.Join(p.home, def)
	}
	return filepath.Join(append([]string{base}, rest...)...)
}

// file is one settings file and what Countersign keeps in it.
type file struct {
	path  string
	set   []setting // JSON or JSONC
	table string    // TOML: body of [mcp_servers.countersign]
	whole string    // a file that belongs to Countersign alone
}

// setting puts value at at. If list is true, at is a list shared with other hooks.
type setting struct {
	at    []string
	value any
	list  bool
}

type obj = map[string]any

func (p paths) hookCommand(name string) string { return shellQuote(p.bin) + " hook --agent " + name }

func (p paths) server(name string, extra obj) obj {
	o := obj{"command": p.bin, "args": []any{"mcp", "--agent", name}}
	for k, v := range extra {
		o[k] = v
	}
	return o
}

func (p paths) toml(name string) string {
	return "command = " + quote(p.bin) + "\nargs = [\"mcp\", \"--agent\", \"" + name + "\"]\n"
}

// group is the Claude-style matcher group that several agents share.
func (p paths) group(name, matcher string, extra obj) obj {
	h := obj{"type": "command", "command": p.hookCommand(name), "timeout": 10}
	for k, v := range extra {
		h[k] = v
	}
	return obj{"matcher": matcher, "hooks": []any{h}}
}

func (p paths) kiro(name, matcher string) obj {
	return obj{"name": name, "trigger": "PreToolUse", "matcher": matcher, "action": obj{"type": "command", "command": p.hookCommand("kiro")}}
}

func one(path string, s ...setting) file { return file{path: path, set: s} }

var mcpServers = []string{"mcpServers", "countersign"}

// Formats were taken from each vendor's documentation in December 2026.
var agents = []agent{
	{name: "claude", title: "Claude Code", bins: []string{"claude"}, dirs: []string{".claude"}, ifHookFails: "blocks", claudeTools: true,
		files: func(p paths) []file {
			return []file{one(p.under("CLAUDE_CONFIG_DIR", ".claude", "settings.json"),
				setting{[]string{"hooks", "PreToolUse"}, p.group("claude", "Bash|PowerShell|Read|Edit|Write|NotebookEdit|Grep|Glob", obj{"onFailure": "block"}), true})}
		}},
	{name: "codex", title: "Codex", bins: []string{"codex"}, dirs: []string{".codex"}, ifHookFails: "runs the command",
		note: "Open Codex, type /hooks and trust the countersign hook. Codex skips it until you do.",
		files: func(p paths) []file {
			return []file{
				one(p.under("CODEX_HOME", ".codex", "hooks.json"), setting{[]string{"hooks", "PreToolUse"}, p.group("codex", "Bash", nil), true}),
				{path: p.under("CODEX_HOME", ".codex", "config.toml"), table: p.toml("codex")}}
		}},
	{name: "cursor", title: "Cursor", bins: []string{"cursor", "cursor-agent"}, dirs: []string{".cursor"}, ifHookFails: "blocks",
		files: func(p paths) []file {
			return []file{
				one(p.under("", ".cursor", "hooks.json"), setting{[]string{"version"}, 1, false},
					setting{[]string{"hooks", "beforeShellExecution"}, obj{"command": p.hookCommand("cursor"), "timeout": 10, "failClosed": true}, true},
					setting{[]string{"hooks", "beforeReadFile"}, obj{"command": p.hookCommand("cursor"), "timeout": 10, "failClosed": true}, true}),
				one(p.under("", ".cursor", "mcp.json"), setting{mcpServers, p.server("cursor", nil), false})}
		}},
	{name: "grok", title: "Grok Build", bins: []string{"grok"}, dirs: []string{".grok"}, ifHookFails: "blocks",
		files: func(p paths) []file {
			return []file{
				{path: p.under("", ".grok", "hooks", "countersign.json"), whole: pretty(obj{"hooks": obj{"PreToolUse": []any{p.group("grok", "Bash|Read|Edit|Write|Grep|read_file|search_replace|grep|list_dir", obj{"failClosed": true})}}})},
				{path: p.under("", ".grok", "config.toml"), table: p.toml("grok")}}
		}},
	{name: "copilot", title: "GitHub Copilot CLI", bins: []string{"copilot"}, dirs: []string{".copilot"}, ifHookFails: "blocks, unless it times out",
		files: func(p paths) []file {
			return []file{
				{path: p.under("COPILOT_HOME", ".copilot", "hooks", "countersign.json"), whole: pretty(obj{"version": 1, "hooks": obj{"preToolUse": []any{
					obj{"type": "command", "bash": p.hookCommand("copilot"), "timeoutSec": 10}}}})},
				one(p.under("COPILOT_HOME", ".copilot", "mcp-config.json"), setting{mcpServers, p.server("copilot", obj{"type": "local", "tools": []any{"*"}}), false})}
		}},
	{name: "gemini", title: "Gemini CLI", bins: []string{"gemini"}, dirs: []string{".gemini/settings.json"}, ifHookFails: "runs the command",
		files: func(p paths) []file {
			return []file{one(p.under("", ".gemini", "settings.json"),
				setting{[]string{"hooks", "BeforeTool"}, p.group("gemini", "run_shell_command|read_file|read_many_files|write_file|replace|grep_search|glob|list_directory", obj{"timeout": 10000, "name": "countersign"}), true},
				setting{mcpServers, p.server("gemini", nil), false})}
		}},
	{name: "antigravity", title: "Antigravity", bins: []string{"agy"}, dirs: []string{".gemini/antigravity", ".gemini/antigravity-ide", ".gemini/antigravity-cli"}, ifHookFails: "blocks",
		files: func(p paths) []file {
			return []file{
				one(p.under("", ".gemini", "config", "hooks.json"), setting{[]string{"countersign"}, obj{"PreToolUse": []any{p.group("antigravity", "run_command|read_file|write_file|edit_file", nil)}}, false}),
				one(p.under("", ".gemini", "config", "mcp_config.json"), setting{mcpServers, p.server("antigravity", nil), false})}
		}},
	{name: "devin", title: "Devin CLI and Windsurf", bins: []string{"devin", "windsurf"}, dirs: []string{".config/devin"}, ifHookFails: "runs the command",
		files: func(p paths) []file {
			return []file{
				one(p.under("", ".config/devin", "config.json"), setting{[]string{"hooks", "PreToolUse"}, p.group("devin", "exec|read|write|edit|grep|glob", nil), true}),
				one(p.under("", ".config/devin", "mcp_config.json"), setting{mcpServers, p.server("devin", nil), false})}
		}},
	{name: "opencode", title: "OpenCode", bins: []string{"opencode"}, dirs: []string{".config/opencode"}, ifHookFails: "blocks",
		files: func(p paths) []file {
			dir := p.under("XDG_CONFIG_HOME", ".config", "opencode")
			conf := filepath.Join(dir, "opencode.json")
			if _, err := os.Stat(conf); err != nil {
				if _, err := os.Stat(conf + "c"); err == nil {
					conf += "c"
				}
			}
			return []file{
				{path: filepath.Join(dir, "plugins", "countersign.js"), whole: strings.Replace(openCodePlugin, "BIN", quote(p.bin), 1)},
				one(conf, setting{[]string{"mcp", "countersign"}, obj{"type": "local", "enabled": true, "command": []any{p.bin, "mcp", "--agent", "opencode"}}, false})}
		}},
	{name: "kiro", title: "Kiro", bins: []string{"kiro", "kiro-cli"}, dirs: []string{".kiro"}, ifHookFails: "blocks",
		note: "Global hooks load in Kiro CLI 3. In the Kiro editor, copy ~/.kiro/hooks/countersign.json into each project's .kiro/hooks folder.",
		files: func(p paths) []file {
			return []file{
				{path: p.under("", ".kiro", "hooks", "countersign.json"), whole: pretty(obj{"version": "v1", "hooks": []any{
					p.kiro("countersign", "shell"), p.kiro("countersign-read", "read"), p.kiro("countersign-write", "write")}})},
				one(p.under("", ".kiro", "settings", "mcp.json"), setting{mcpServers, p.server("kiro", nil), false})}
		}},
}

const openCodePlugin = `// Written by Countersign. "countersign remove opencode" deletes it.
import { spawnSync } from "node:child_process";
const bin = BIN;
export const Countersign = async () => ({
  "tool.execute.before": async (input, output) => {
    if (!["bash", "shell", "read", "write", "edit", "grep", "glob", "list"].includes(input.tool)) return;
    const r = spawnSync(bin, ["hook", "--agent", "opencode"], {
      input: JSON.stringify({ tool_name: input.tool, tool_input: output.args }), encoding: "utf8", timeout: 10000 });
    if (r.status !== 0) throw new Error((r.stderr || "").trim() || "Blocked by Countersign: the hook could not run.");
  },
});
`

func (a agent) found(p paths) bool {
	for _, b := range a.bins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	for _, d := range a.dirs {
		if _, err := os.Stat(filepath.Join(p.home, d)); err == nil {
			return true
		}
	}
	return false
}
