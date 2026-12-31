package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// These patterns find common ways to run a protected operation directly. They
// guide cooperative agents and are not a security boundary: a determined agent
// can write the command another way. What stops it for real is that the agent
// has no credential that can do these things.
var (
	protected = regexp.MustCompile(`(?i)\baws\b.*\b(rds\s+delete-|s3\s+rb\b|s3api\s+delete-bucket\b|ec2\s+(stop-instances|terminate-instances|authorize-security-group-ingress)\b|iam\s+(attach|put|create|delete|update)-)` +
		`|\b(terraform|tofu)\b.*\b(apply|destroy)\b` +
		`|\bgh\b.*\brepo\s+delete\b|\bgh\b.*\brepo\s+edit\b.*--visibility[=\s]+["']?public\b` +
		`|\bgh\b.*\bapi\b.*(-X\s*|--method[\s=]+)["']?DELETE\b.*\brepos/[^/\s]+/[^/\s]+(\s|$)|\bgh\b.*\bapi\b.*\brepos/[^/\s]+/[^/\s]+\s.*(DELETE\b|\bprivate=false\b|\bvisibility=public\b)` +
		`|\bdoctl\b.*\b(droplet|databases?|dbs?)\s+(delete|del|d|rm)\b|\bdoctl\b.*\bdroplet-action\s+(power-off|shutdown)\b` +
		`|\b(vercel|vc)\b.*\bprojects?\s+(remove|rm)\b|\brailway\s+(service\s+(\S+\s+)?|project\s+)?(delete|remove|rm)(\s|$)` +
		`|\bsupabase\b.*\bprojects\s+delete\b|\brender\b.*\bservices\s+(delete|suspend)\b` +
		`|\bgcloud\b.*\b(instances\s+(delete|stop)|databases\s+delete|projects\s+delete)\b|\bfirebase\b.*\b(hosting:disable|firestore:delete|firestore:databases:delete)\b` +
		`|\baz\s+ad\s+user\s+delete\b|\baz\s+ad\s+user\s+update\b.*--account-enabled[=\s]+false\b|\bgam\b.*\b(suspend\s+users?|delete\s+users?|suspended\s+(on|true)|create\s+admin)\b` +
		`|\b(sf|sfdx)\b.*\b(delete\s+record|data:record:delete|assign\s+permset(license)?|org:assign:permset)\b|\bslack\s+api\s+conversations\.(archive|inviteShared)\b` +
		`|\bant\s+(\S+\s+)*(beta:)?organization(:[a-z-]+)+\s+(archive|delete|remove|update|set|approve)\b` +
		`|\bglab\b.*\brepo\s+(delete|archive)\b|\bhelm\s+(uninstall|delete)\b|\bnetlify\b.*\bsites:delete\b|\bheroku\b.*\b(apps:(destroy|delete)|maintenance:on|addons:destroy)\b` +
		`|\bkubectl\b.*\sdelete\s.*\b(ns|namespaces?|deploy|deployments?)\b|\bkubectl\b.*\sscale\s.*--replicas[=\s]+0\b` +
		`|\b(mongosh?)\b.*\b(drop|dropDatabase|deleteMany)\(` +
		`|\baz\s+(vm\s+(delete|deallocate)|group\s+delete)\b|\bstripe\b.*\b(refunds\s+create|(subscriptions\s+cancel|customers\s+delete))\b` +
		`|\.worlo-keys/?(["']?(\s|$)|keys\b|data\b|config\.json\b)|\bworlo-keys\S*\s+(trust|connect|remove|leave|join|health\s+o(?:n|ff)|gate\s+(key|add|renew|remove))\b|\.countersign/config\.json\b` + // the user's own keys and who may approve
		`|\bgit\b.*\bpush\b.*\s(--force\b|--mirror\b|-f\b|\+\S)`)
	githubAPI   = regexp.MustCompile(`(?i)\bgh\b.*\bapi\b.*\b(protection|collaborators)\b`)
	githubWrite = regexp.MustCompile(`(?i)(\s-X\s*|--method[\s=]+)["']?(PUT|POST|PATCH|DELETE)|\s(-f|-F|--field|--raw-field|--input)\b`)
	// Direct calls to the APIs of the connected providers.
	providerAPI   = regexp.MustCompile(`(?i)\b(curl|wget|https?|xh)\b.*\b(api\.(github|digitalocean|vercel|supabase|render|cloudflare|stripe|netlify|heroku|notion|hubapi|razorpay)\.com|api-m\.(sandbox\.)?paypal\.com|[a-z0-9-]+\.(okta|okta-emea|oktapreview|okta-gov)\.com/api|graph\.microsoft\.com|hub\.docker\.com/v2|(www\.)?zohoapis\.(com|eu|in|com\.au|jp)|api\.xero\.com|(sandbox-)?quickbooks\.api\.intuit\.com|api\.canva\.com/rest|api\.openai\.com/v1/organization|api\.anthropic\.com/v1/organizations|[a-z0-9-]+\.bamboohr\.com/api|slack\.com/api|[a-z0-9.-]+\.my\.salesforce\.com|gitlab\.com/api|app\.terraform\.io/api|management\.azure\.com|[a-z]+\.googleapis\.com)/`)
	providerWrite = regexp.MustCompile(`(?i)(\s-X\s*|--(request|method)[\s=]+|\bhttps?\s+|\bxh\s+)["']?DELETE\b|/(pause|suspend|stop|deallocate|disable|archive|actions/(apply|lock|safe-delete))\b|/conversations\.(archive|inviteShared)\b|/gdpr-delete\b|/spend_limits?\b.*\s(-d|--data\S*|-X\s*POST)\b|/organization/users/\S+.*\bowner\b|/api_keys/\S+.*\b(inactive|archived)\b|/tables/employmentStatus\b.*\s(-d|--data\S*|-X\s*POST)\b|/(captures|payments)/[^/\s]+/refund\b|/subscriptions/[^/\s]+/cancel\b|/lifecycle/deactivate\b|/makeAdmin\b|/status/void\b|\boperation=(void|delete)\b|\bVOIDED\b|/orgs/[^/\s]+/members/\S+.*\bowner\b|/(users/[^/\s]+/roles|roleAssignments)\b.*\s(-d|--data\S*)\b|\baccountEnabled\b.*\bfalse\b|\bsuspended\b.*\btrue\b|\bin_trash\b.*\btrue\b|\bIsActive\b.*\bfalse\b|/PermissionSetAssignment\b|/v1/refunds\b.*\s(-d|--data\S*|-X\s*POST)\b`)
	// SQL is looked for in the whole command, because it may hold semicolons.
	sqlDrop = regexp.MustCompile(`(?is)\b(psql|mysql|mariadb)\b[^&|]*\b(drop\s+(table|database|schema)|truncate)\b|\b(drop\s+(table|database|schema)|truncate)\b[^&|]*\|\s*(\S+\s+)?(psql|mysql|mariadb)\b`)
	// Separate commands are judged separately, so "git push && tail -f log" passes.
	separators = regexp.MustCompile(`&&|\|\||[;|\n]`)
	shellTool  = regexp.MustCompile(`(?i)bash|shell|exec|command|terminal|cmd`)
	// An agent's own file tools can open the keys without any command.
	keyFiles = regexp.MustCompile(`(?i)(^|/)(\.worlo-keys(/(keys|data|config\.json)(/.*)?)?|\.countersign(/config\.json)?)$`)
	pathKey  = regexp.MustCompile(`(?i)path|file|dir|include|glob|pattern`)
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
	blocked    = "Blocked by Worlo: this command needs approval. Call the countersign list_operations tool, then request_operation, to ask for the exact operation. If no listed operation fits, stop and ask the user. Do not look for another way to run it."
	keysOnly   = "Blocked by Worlo: these files hold the user's keys. An agent must not open or change them. Ask the user instead."
	unreadable = "Blocked by Worlo: the hook could not read this tool call."
)

// opensKeys looks only at the places a file tool names, never at the text it
// reads or writes, so a document that mentions the folder is left alone.
func opensKeys(name string, v any) bool {
	switch v := v.(type) {
	case string:
		return pathKey.MatchString(name) && keyFiles.MatchString(path.Clean(strings.ReplaceAll(v, "\\", "/")))
	case []any:
		for _, x := range v {
			if opensKeys(name, x) {
				return true
			}
		}
	case map[string]any:
		for k, x := range v {
			if opensKeys(k, x) {
				return true
			}
		}
	}
	return false
}

// judge reads any supported agent's event and says why it is refused, or nothing.
func judge(in io.Reader) string {
	var e map[string]any
	// Cursor sends the whole file along with its name.
	if json.NewDecoder(io.LimitReader(in, 64<<20)).Decode(&e) != nil || e == nil {
		return unreadable
	}
	cmd, file, ok := toolCall(e)
	switch {
	case !ok:
		return unreadable
	case opensKeys("", file):
		return keysOnly
	case isProtected(cmd):
		return blocked
	}
	return ""
}

// toolCall finds the shell command, or what a file tool was given. ok is false
// when this is a shell call, or may be one, but its command cannot be read.
func toolCall(e map[string]any) (cmd string, file any, ok bool) {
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
	shell := tool == "" || shellTool.MatchString(tool)
	if s, is := input.(string); is { // some agents send the arguments as JSON text
		if json.Unmarshal([]byte(s), &input) != nil {
			return "", nil, !shell
		}
	}
	if !shell {
		return "", input, true
	}
	if f, is := e["file_path"].(string); is && tool == "" { // Cursor, before it reads a file
		return "", map[string]any{"file_path": f}, true
	}
	if input == nil {
		input = e // Cursor puts the command at the top level
	}
	args, _ := input.(map[string]any)
	for _, k := range []string{"command", "CommandLine", "cmd"} {
		switch v := args[k].(type) {
		case string:
			return v, nil, true
		case []any:
			parts := make([]string, len(v))
			for i, p := range v {
				parts[i] = fmt.Sprint(p)
			}
			return strings.Join(parts, " "), nil, true
		}
	}
	return "", nil, false
}

// hook answers in the way each agent understands and returns the exit code.
// Passing a command never grants it: the agent's own permission rules still apply.
func hook(agent string, in io.Reader, out, msg io.Writer) int {
	reason := judge(in)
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
