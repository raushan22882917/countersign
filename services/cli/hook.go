package main

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// These patterns find common ways to run a protected operation directly. They
// guide cooperative agents and are not a security boundary: a determined agent
// can write the command another way. What stops it for real is that the agent
// has no credential that can do these things.
var (
	protected = regexp.MustCompile(`(?i)\baws\b.*\b(rds\s+delete-|s3\s+rb\b|s3api\s+delete-bucket\b|iam\s+(attach|put|create|delete|update)-)` +
		`|\b(terraform|tofu)\b.*\b(apply|destroy)\b` +
		`|\bgh\b.*\brepo\s+delete\b` +
		`|\bdoctl\b.*\b(droplet|databases?|dbs?)\s+(delete|del|d|rm)\b|\bdoctl\b.*\bdroplet-action\s+(power-off|shutdown)\b` +
		`|\b(vercel|vc)\b.*\bprojects?\s+(remove|rm)\b|\brailway\s+(service\s+(\S+\s+)?|project\s+)?(delete|remove|rm)(\s|$)` +
		`|\bsupabase\b.*\bprojects\s+delete\b|\brender\b.*\bservices\s+(delete|suspend)\b` +
		`|\bgcloud\b.*\b(instances\s+(delete|stop)|databases\s+delete|projects\s+delete)\b|\bfirebase\b.*\b(hosting:disable|firestore:delete|firestore:databases:delete)\b` +
		`|\baz\s+ad\s+user\s+delete\b|\baz\s+ad\s+user\s+update\b.*--account-enabled[=\s]+false\b|\bgam\b.*\b(suspend\s+users?|delete\s+users?|suspended\s+(on|true)|create\s+admin)\b` +
		`|\b(sf|sfdx)\b.*\b(delete\s+record|data:record:delete|assign\s+permset(license)?|org:assign:permset)\b|\bslack\s+api\s+conversations\.(archive|inviteShared)\b` +
		`|\bglab\b.*\brepo\s+(delete|archive)\b|\bhelm\s+(uninstall|delete)\b|\bnetlify\b.*\bsites:delete\b|\bheroku\b.*\b(apps:(destroy|delete)|maintenance:on|addons:destroy)\b` +
		`|\bkubectl\b.*\sdelete\s.*\b(ns|namespaces?|deploy|deployments?)\b|\bkubectl\b.*\sscale\s.*--replicas[=\s]+0\b` +
		`|\b(mongosh?)\b.*\b(drop|dropDatabase|deleteMany)\(` +
		`|\baz\s+(vm\s+(delete|deallocate)|group\s+delete)\b|\bstripe\b.*\b(refunds\s+create|(subscriptions\s+cancel|customers\s+delete))\b` +
		`|\bgit\b.*\bpush\b.*\s(--force\b|--mirror\b|-f\b|\+\S)`)
	githubAPI   = regexp.MustCompile(`(?i)\bgh\b.*\bapi\b.*\b(protection|collaborators)\b`)
	githubWrite = regexp.MustCompile(`(?i)(\s-X\s*|--method[\s=]+)["']?(PUT|POST|PATCH|DELETE)|\s(-f|-F|--field|--raw-field|--input)\b`)
	// Direct calls to the APIs of the connected providers.
	providerAPI   = regexp.MustCompile(`(?i)\b(curl|wget|https?|xh)\b.*\b(api\.(github|digitalocean|vercel|supabase|render|cloudflare|stripe|netlify|heroku|notion|hubapi|razorpay)\.com|api-m\.(sandbox\.)?paypal\.com|[a-z0-9-]+\.(okta|okta-emea|oktapreview|okta-gov)\.com/api|graph\.microsoft\.com|hub\.docker\.com/v2|(www\.)?zohoapis\.(com|eu|in|com\.au|jp)|api\.xero\.com|(sandbox-)?quickbooks\.api\.intuit\.com|api\.canva\.com/rest|slack\.com/api|[a-z0-9.-]+\.my\.salesforce\.com|gitlab\.com/api|app\.terraform\.io/api|management\.azure\.com|[a-z]+\.googleapis\.com)/`)
	providerWrite = regexp.MustCompile(`(?i)(\s-X\s*|--(request|method)[\s=]+|\bhttps?\s+|\bxh\s+)["']?DELETE\b|/(pause|suspend|stop|deallocate|disable|archive|actions/(apply|lock|safe-delete))\b|/conversations\.(archive|inviteShared)\b|/gdpr-delete\b|/(captures|payments)/[^/\s]+/refund\b|/subscriptions/[^/\s]+/cancel\b|/lifecycle/deactivate\b|/makeAdmin\b|/status/void\b|\boperation=(void|delete)\b|\bVOIDED\b|/orgs/[^/\s]+/members/\S+.*\bowner\b|/(users/[^/\s]+/roles|roleAssignments)\b.*\s(-d|--data\S*)\b|\baccountEnabled\b.*\bfalse\b|\bsuspended\b.*\btrue\b|\bin_trash\b.*\btrue\b|\bIsActive\b.*\bfalse\b|/PermissionSetAssignment\b|/v1/refunds\b.*\s(-d|--data\S*|-X\s*POST)\b`)
	// SQL is looked for in the whole command, because it may hold semicolons.
	sqlDrop = regexp.MustCompile(`(?is)\b(psql|mysql|mariadb)\b[^&|]*\b(drop\s+(table|database|schema)|truncate)\b|\b(drop\s+(table|database|schema)|truncate)\b[^&|]*\|\s*(\S+\s+)?(psql|mysql|mariadb)\b`)
	// Separate commands are judged separately, so "git push && tail -f log" passes.
	separators = regexp.MustCompile(`&&|\|\||[;|\n]`)
	shellTool  = regexp.MustCompile(`(?i)bash|shell|exec|command|terminal|cmd`)
)

func isProtected(cmd string) bool {
	cmd = strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(cmd)
	if sqlDrop.MatchString(cmd) {
		return true
	}
	for _, part := range separators.Split(cmd, -1) {
		if protected.MatchString(part) || githubAPI.MatchString(part) && githubWrite.MatchString(part) ||
			providerAPI.MatchString(part) && providerWrite.MatchString(part) {
			return true
		}
	}
	return false
}

const (
	blocked    = "Blocked by Countersign: this command needs approval. Call the countersign list_operations tool, then request_operation, to ask for the exact operation. If no listed operation fits, stop and ask the user. Do not look for another way to run it."
	unreadable = "Blocked by Countersign: the hook could not read this tool call."
)

// shellCommand finds the command in any supported agent's event. ok is false
// when this is a shell call, or may be one, but its command cannot be read.
func shellCommand(in io.Reader) (cmd string, ok bool) {
	var e map[string]any
	if json.NewDecoder(io.LimitReader(in, 16<<20)).Decode(&e) != nil || e == nil {
		return "", false
	}
	tool, input := "", any(nil)
	for _, k := range []string{"tool_name", "toolName"} {
		if s, is := e[k].(string); is {
			tool = s
		}
	}
	for _, k := range []string{"tool_input", "toolInput", "toolArgs"} {
		if v := e[k]; v != nil {
			input = v
		}
	}
	if c, is := e["toolCall"].(map[string]any); is { // Antigravity
		tool, _ = c["name"].(string)
		input = c["args"]
	}
	if tool != "" && !shellTool.MatchString(tool) {
		return "", true
	}
	if s, is := input.(string); is { // some agents send the arguments as JSON text
		if json.Unmarshal([]byte(s), &input) != nil {
			return "", false
		}
	}
	if input == nil {
		input = e // Cursor puts the command at the top level
	}
	args, _ := input.(map[string]any)
	for _, k := range []string{"command", "CommandLine", "cmd"} {
		switch v := args[k].(type) {
		case string:
			return v, true
		case []any:
			parts := make([]string, len(v))
			for i, p := range v {
				parts[i] = fmt.Sprint(p)
			}
			return strings.Join(parts, " "), true
		}
	}
	return "", false
}

// hook answers in the way each agent understands and returns the exit code.
// Passing a command never grants it: the agent's own permission rules still apply.
func hook(agent string, in io.Reader, out, msg io.Writer) int {
	reason := ""
	if cmd, ok := shellCommand(in); !ok {
		reason = unreadable
	} else if isProtected(cmd) {
		reason = blocked
	}
	answer := func(v map[string]any) int {
		json.NewEncoder(out).Encode(v)
		return 0
	}
	switch agent {
	case "cursor":
		if reason == "" {
			return answer(map[string]any{"permission": "allow"})
		}
		return answer(map[string]any{"permission": "deny", "user_message": reason, "agent_message": reason})
	case "copilot":
		if reason != "" {
			return answer(map[string]any{"permissionDecision": "deny", "permissionDecisionReason": reason})
		}
		return 0 // "allow" would skip Copilot's own prompt, so say nothing
	case "antigravity", "grok":
		if reason == "" {
			return answer(map[string]any{"decision": "allow"})
		}
		return answer(map[string]any{"decision": "deny", "reason": reason})
	}
	if reason == "" {
		return 0
	}
	fmt.Fprintln(msg, reason)
	return 2
}
