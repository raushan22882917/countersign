// Command countersign is the client for people and AI agents: a command line, a
// hook that blocks protected commands, and an MCP server.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"countersign/packages/catalog"
)

const usage = `usage:
  countersign operations
  countersign request TYPE --account A --reason R name=value ...
  countersign status ID
  countersign wait ID
  countersign cancel ID

Connect coding agents:
  countersign setup [--url URL] [--code CODE] [--dry-run] [--yes] [--new-token] [AGENT ...]
  countersign check
  countersign remove [--dry-run] [--yes] [AGENT ...]

Run by the agents themselves:
  countersign hook --agent NAME
  countersign mcp --agent NAME

COUNTERSIGN_URL and COUNTERSIGN_TOKEN override the saved settings.`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if len(args) == 3 && args[1] == "--agent" {
		agentName = args[2]
	}
	var err error
	switch args[0] {
	case "hook":
		os.Exit(hook(agentName, os.Stdin, os.Stdout, os.Stderr))
	case "setup":
		err = setup(args[1:], true)
	case "remove":
		err = setup(args[1:], false)
	case "check":
		err = check(os.Stdout)
	case "mcp":
		err = serveMCP(os.Stdin, os.Stdout)
	default:
		var out string
		if out, err = command(args); err == nil {
			fmt.Println(out)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// agentName is the coding agent this process works for. Each may have its own token.
var agentName string

func call(method, path string, in any) (map[string]any, error) {
	out, refused, err := callOnce(method, path, in)
	if refused == "" {
		return out, err
	}
	// The token was stopped or is too old. A refused call did nothing, so it is safe to send again.
	if again, e := renew(agentName, refused); e != nil {
		return nil, e
	} else if again {
		out, _, err = callOnce(method, path, in)
	}
	return out, err
}

// callOnce also returns the token if the server did not accept it.
func callOnce(method, path string, in any) (out map[string]any, refused string, err error) {
	base, tok := credentials(agentName)
	if base == "" || tok == "" {
		return nil, "", errors.New("no token is saved for this agent; run `countersign setup`")
	}
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	req, err := http.NewRequest(method, strings.TrimSuffix(base, "/")+path, bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", "countersign ("+agentName+")") // lets the dashboard show which agents are set up
	res, err := (&http.Client{Timeout: 40 * time.Second}).Do(req)
	if err != nil {
		return nil, "", errors.New("the control server could not be reached, so nothing was requested")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		refused = tok
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return nil, refused, fmt.Errorf("the control server answered %d", res.StatusCode)
	}
	if res.StatusCode >= 300 {
		return nil, refused, fmt.Errorf("%v", out["error"])
	}
	return out, "", nil
}

func command(a []string) (string, error) {
	need := func(n int) error {
		if len(a) < n {
			return errors.New(usage)
		}
		return nil
	}
	switch a[0] {
	case "operations":
		return operations()
	case "request":
		if err := need(2); err != nil {
			return "", err
		}
		account, reason, params := "", "", map[string]string{}
		for i := 2; i < len(a); i++ {
			switch {
			case a[i] == "--account" && i+1 < len(a):
				i++
				account = a[i]
			case a[i] == "--reason" && i+1 < len(a):
				i++
				reason = a[i]
			default:
				k, v, ok := strings.Cut(a[i], "=")
				if !ok {
					return "", fmt.Errorf("expected name=value, got %q", a[i])
				}
				params[k] = v
			}
		}
		return request(a[1], account, reason, params)
	case "status":
		if err := need(2); err != nil {
			return "", err
		}
		return status(a[1], 0)
	case "wait":
		if err := need(2); err != nil {
			return "", err
		}
		return status(a[1], 24*time.Hour)
	case "cancel":
		if err := need(2); err != nil {
			return "", err
		}
		_, err := call("POST", "/v1/requests/"+a[1]+"/cancel", nil)
		return "Cancelled.", err
	}
	return "", errors.New(usage)
}

func operations() (string, error) {
	out, err := call("GET", "/v1/catalog", nil)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	exs, _ := out["executors"].([]any)
	for _, e := range exs {
		x := e.(map[string]any)
		if x["online"] != true {
			continue
		}
		accounts, _ := x["accounts"].(map[string]any)
		for acc, types := range accounts {
			for _, t := range types.([]any) {
				op := catalog.All[t.(string)]
				fmt.Fprintf(&b, "%s  account=%s\n  %s.", t, acc, op.Title)
				for _, p := range op.Parameters {
					fmt.Fprintf(&b, " %s=%s", p.Name, p.Example)
				}
				b.WriteString("\n")
			}
		}
	}
	if b.Len() == 0 {
		return "No executor is connected.", nil
	}
	return strings.TrimSpace(b.String()), nil
}

func request(typ, account, reason string, params map[string]string) (string, error) {
	out, err := call("POST", "/v1/intents", map[string]any{"type": typ, "account": account, "justification": reason, "parameters": params})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Waiting for approval by %v person(s). Nothing has run yet.\nRequest: %v\n%v", out["approvals_required"], out["request_id"], out["url"]), nil
}

var final = []string{"succeeded", "failed", "unknown", "denied", "expired", "cancelled"}

func status(id string, wait time.Duration) (string, error) {
	state, end := "", time.Now().Add(wait)
	for {
		q := ""
		if state != "" {
			q = "?wait=25&state=" + state
		}
		out, err := call("GET", "/v1/requests/"+id+q, nil)
		if err != nil {
			return "", err
		}
		state, _ = out["state"].(string)
		if !time.Now().Before(end) || slices.Contains(final, state) {
			d, _ := out["detail"].(string)
			if d != "" {
				d = ": " + d
			}
			return state + d, nil
		}
	}
}

type rpc struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string          `json:"protocolVersion"`
		Name            string          `json:"name"`
		Arguments       json.RawMessage `json:"arguments"`
	} `json:"params"`
}

func serveMCP(in io.Reader, out io.Writer) error {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	obj := func(req []string, p map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": p, "required": req, "additionalProperties": false}
	}
	tools := []map[string]any{
		{"name": "list_operations", "description": "List the protected operations that can be requested, with their accounts and parameters.", "inputSchema": obj([]string{}, map[string]any{})},
		{"name": "request_operation", "description": "Ask people to approve one exact protected operation. It runs only after approval, and not by you.", "inputSchema": obj([]string{"type", "account", "parameters", "reason"}, map[string]any{
			"type": str("Operation type from list_operations"), "account": str("Account from list_operations"), "reason": str("Why this is needed, in plain words. Approvers see it marked as unverified."),
			"parameters": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}})},
		{"name": "check_request", "description": "Read the state of a request. People have about five minutes to decide. Use wait instead of calling repeatedly.", "inputSchema": obj([]string{"request_id"}, map[string]any{"request_id": str("Request ID"), "wait": map[string]any{"type": "boolean", "description": "Wait up to 50 seconds for the final result"}})},
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 4<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		var m rpc
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "Parse error"}})
			continue
		}
		if len(m.ID) == 0 {
			continue // a notification
		}
		res := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		switch m.Method {
		case "initialize":
			v := m.Params.ProtocolVersion
			if !slices.Contains([]string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}, v) {
				v = "2025-06-18"
			}
			res["result"] = map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "countersign", "version": "0.2.0"}}
		case "ping":
			res["result"] = map[string]any{}
		case "tools/list":
			res["result"] = map[string]any{"tools": tools}
		case "tools/call":
			text, err := callTool(m.Params.Name, m.Params.Arguments)
			if err != nil {
				text = err.Error()
			}
			res["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": err != nil}
		default:
			res["error"] = map[string]any{"code": -32601, "message": "Method not found"}
		}
		if err := enc.Encode(res); err != nil {
			return err
		}
	}
	return sc.Err()
}

func callTool(name string, raw json.RawMessage) (string, error) {
	var a struct {
		Type       string            `json:"type"`
		Account    string            `json:"account"`
		Reason     string            `json:"reason"`
		Parameters map[string]string `json:"parameters"`
		RequestID  string            `json:"request_id"`
		Wait       bool              `json:"wait"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", errors.New("the arguments are not valid")
		}
	}
	switch name {
	case "list_operations":
		return operations()
	case "request_operation":
		return request(a.Type, a.Account, a.Reason, a.Parameters)
	case "check_request":
		if !regexp.MustCompile(`^req_[a-z0-9]+$`).MatchString(a.RequestID) {
			return "", errors.New("that is not a request ID")
		}
		if a.Wait {
			return status(a.RequestID, 30*time.Second) // one more 25 second poll may follow
		}
		return status(a.RequestID, 0)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}
