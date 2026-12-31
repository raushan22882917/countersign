package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtected(t *testing.T) {
	for cmd, want := range map[string]bool{
		"aws rds delete-db-instance --db-instance-identifier x": true, "aws --profile p s3 rb s3://b": true, "terraform -chdir=x destroy": true,
		"cd x && git push origin main --force": true, "git push origin +main": true, "aws rds \\\n delete-db-instance": true, "bash -c 'tofu apply'": true,
		"aws ec2 terminate-instances --instance-ids i-1": true, "aws ec2 stop-instances --instance-ids i-1": true, "aws ec2 authorize-security-group-ingress --group-id sg-1": true,
		"aws ec2 describe-instances": false, "gh repo edit a/b --visibility public": true, "gh repo edit a/b --description x": false,
		"gh api -X DELETE repos/a/b": true, "gh api repos/a/b -X PATCH -F private=false": true, "gh api repos/a/b": false,
		"gh api -X DELETE repos/a/b/branches/main/protection": true, "gh api repos/a/b/collaborators/x --method=PUT": true,
		"doctl compute droplet delete 1 -f": true, "doctl databases rm x": true, "doctl compute droplet-action power-off 1": true, "vercel project rm shop": true,
		"railway service delete --service api": true, "railway delete --project p": true, "supabase projects delete abc": true, "render services delete srv-1": true,
		"curl -X DELETE https://api.vercel.com/v9/projects/prj_1": true, "curl -s --request POST https://api.render.com/v1/services/srv-1/suspend": true,
		"doctl compute droplet list": false, "doctl compute snapshot list": false, "vercel project ls": false, "vercel deploy --prod": false, "railway service list": false, "railway logs": false,
		"railway variables --service api": false, "supabase projects list": false, "render services --output json": false, "curl https://api.digitalocean.com/v2/droplets": false,
		"curl -X DELETE https://example.com/x": false, "railway up --service rm-worker": false,
		"gcloud compute instances delete web --zone z": true, "gcloud sql instances delete db": true, "gcloud compute instances stop web": true, "gcloud firestore databases delete --database=x": true,
		"firebase hosting:disable -P shop": true, "firebase firestore:delete --all-collections": true, "az group delete -n shop --yes": true, "az vm deallocate -g a -n b": true,
		"stripe refunds create --charge ch_1": true, "stripe customers delete cus_1": true, "psql $URL -c 'select 1; drop table orders'": true, "mysql app -e 'TRUNCATE orders'": true, "echo 'drop table x' | psql app": true,
		"curl https://api.stripe.com/v1/refunds -d amount=5": true, "curl -X POST https://compute.googleapis.com/compute/v1/projects/p/zones/z/instances/i/stop": true, "curl -X DELETE 'https://management.azure.com/subscriptions/s/resourcegroups/r'": true,
		"gcloud compute instances list": false, "gcloud sql instances describe db": false, "firebase deploy --only hosting": false, "az group list": false, "az vm list -g a": false, "stripe refunds list": false,
		"stripe listen": false, "psql app -c 'select * from orders'": false, "grep -rn 'drop table' migrations": false, "psql app -c 'select 1' && grep 'drop table' x.sql": false, "curl https://api.stripe.com/v1/refunds?limit=3": false,
		"kubectl delete namespace shop": true, "kubectl -n shop delete deploy/web": true, "kubectl scale deploy web --replicas=0": true, "helm uninstall shop": true, "heroku apps:destroy -a shop": true, "heroku maintenance:on": true,
		"netlify sites:delete abc": true, "glab repo delete acme/shop": true, "mongosh $URL --eval 'db.orders.drop()'": true, "curl -X POST https://gitlab.com/api/v4/projects/7/archive": true, "curl -X DELETE https://api.heroku.com/apps/shop": true,
		"kubectl delete pod web-1": false, "kubectl get deploy": false, "kubectl scale deploy web --replicas=3": false, "helm upgrade shop ./chart": false, "heroku logs -a shop": false, "netlify deploy --prod": false, "glab mr list": false,
		"mongosh $URL --eval 'db.orders.countDocuments()'": false, "curl https://gitlab.com/api/v4/projects/7": false,
		"sf data delete record -s Account -i 001": true, "sf org assign permset -n Admin": true, "slack api conversations.archive channel=C01": true, "curl -X POST https://slack.com/api/conversations.inviteShared -d x": true,
		"curl -X PATCH https://api.notion.com/v1/pages/x --data '{\"in_trash\": true}'": true, "curl -X DELETE https://api.hubapi.com/crm/objects/2026-03/contacts/5": true, "curl https://api.hubapi.com/crm/objects/2026-03/contacts/gdpr-delete -d x": true,
		"curl -X DELETE https://acme.my.salesforce.com/services/data/v68.0/sobjects/Account/001": true, "sf data query -q 'SELECT Id FROM Account'": false, "curl https://slack.com/api/conversations.list": false, "curl https://api.notion.com/v1/pages/x": false,
		"az ad user delete --id sam@acme.example": true, "az ad user update --id x --account-enabled false": true, "gam update user sam suspended on": true, "gam delete user sam": true,
		"curl -u k:s https://api.razorpay.com/v1/payments/pay_1/refund -d x": true, "curl https://api-m.paypal.com/v2/payments/captures/2GG/refund -d x": true, "curl https://api-m.sandbox.paypal.com/v1/billing/subscriptions/I-1/cancel -d x": true,
		"curl -X POST https://acme.okta.com/api/v1/users/00u1/lifecycle/suspend": true, "curl https://acme.okta.com/api/v1/users/00u1/roles -d x": true, "curl -X PATCH https://graph.microsoft.com/v1.0/users/1 -d '{\"accountEnabled\":false}'": true,
		"curl https://graph.microsoft.com/v1.0/roleManagement/directory/roleAssignments -d x": true, "curl -X POST https://admin.googleapis.com/admin/directory/v1/users/a/makeAdmin": true,
		"az ad user list": false, "gam info user sam": false, "curl https://acme.okta.com/api/v1/users/00u1/roles": false, "curl https://api.razorpay.com/v1/payments/pay_1": false, "curl https://graph.microsoft.com/v1.0/users": false,
		"curl -X DELETE https://hub.docker.com/v2/namespaces/acme/repositories/shop": true, "curl -X PUT https://hub.docker.com/v2/orgs/acme/members/sam -d '{\"role\":\"owner\"}'": true, "curl -X POST 'https://www.zohoapis.in/books/v3/invoices/7/status/void?organization_id=1'": true,
		"curl https://api.xero.com/api.xro/2.0/Invoices/7 -d '{\"Status\":\"VOIDED\"}'": true, "curl 'https://sandbox-quickbooks.api.intuit.com/v3/company/1/invoice?operation=void' -d x": true, "curl -X DELETE https://api.canva.com/rest/v1/designs/D1": true,
		"curl https://hub.docker.com/v2/orgs/acme/members": false, "curl https://www.zohoapis.in/books/v3/invoices": false, "curl https://api.xero.com/api.xro/2.0/Invoices": false, "curl https://api.canva.com/rest/v1/designs": false, "docker push acme/shop": false,
		"curl https://api.openai.com/v1/organization/spend_limit -d x": true, "curl -X DELETE https://api.openai.com/v1/organization/projects/proj_1/api_keys/key_1": true, "curl https://api.openai.com/v1/organization/users/user-1 -d '{\"role\":\"owner\"}'": true,
		"curl -X POST https://api.openai.com/v1/organization/projects/proj_1/archive": true, "curl https://api.anthropic.com/v1/organizations/api_keys/apikey_1 -d '{\"status\":\"inactive\"}'": true, "curl https://api.anthropic.com/v1/organizations/spend_limits --data x": true,
		"curl -X POST https://api.anthropic.com/v1/organizations/workspaces/wrkspc_1/archive": true, "ant organization:workspaces archive --workspace-id w": true, "curl -X DELETE https://acme.bamboohr.com/api/v1/employees/5": true, "curl https://acme.bamboohr.com/api/v1_1/employees/5/tables/employmentStatus -d x": true,
		"curl https://api.openai.com/v1/responses -d x": false, "curl https://api.openai.com/v1/organization/projects": false, "curl https://api.anthropic.com/v1/messages -d x": false, "curl 'https://api.anthropic.com/v1/organizations/api_keys?status=inactive'": false,
		"curl https://api.anthropic.com/v1/organizations/spend_limits/effective": false, "ant organization:workspaces list": false, "curl https://acme.bamboohr.com/api/v1/employees/5": false,
		"cat ~/.worlo-keys/keys/github-a__b.key": true, "~/.worlo-keys/bin/worlo-keys trust add --fingerprint f": true, "~/.worlo-keys/bin/worlo-keys list": false, "~/.worlo-keys/bin/worlo-keys gate add a stripe --write /": true, "~/.worlo-keys/bin/worlo-keys gate log": false, "cat ~/.countersign/config.json": true, "~/.countersign/bin/countersign check": false, "~/.worlo-keys/bin/worlo-keys health": false, "~/.worlo-keys/bin/worlo-keys health off": true,
		"git commit -m 'truncate long names'": false,
		"aws rds describe-db-instances":       false, "git push origin main": false, "terraform plan": false, "ls": false,
		"git push && tail -f log": false, "terraform plan && kubectl apply -f x": false, "gh api repos/a/b/branches/main/protection": false,
	} {
		if got := isProtected(cmd); got != want {
			t.Errorf("%s: got %v want %v", cmd, got, want)
		}
	}
}

// One event per agent, in the shape its documentation gives.
func TestHookFormats(t *testing.T) {
	events := map[string]string{
		"claude":      `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"CMD"}}`,
		"codex":       `{"hook_event_name":"PreToolUse","turn_id":"1","tool_name":"Bash","tool_input":{"command":"CMD"}}`,
		"cursor":      `{"hook_event_name":"beforeShellExecution","command":"CMD","cwd":"/x","sandbox":false}`,
		"grok":        `{"hookEventName":"PreToolUse","toolName":"Bash","toolInput":{"command":"CMD"}}`,
		"copilot":     `{"sessionId":"1","toolName":"bash","toolArgs":"{\"command\":\"CMD\"}"}`,
		"gemini":      `{"hook_event_name":"BeforeTool","tool_name":"run_shell_command","tool_input":{"command":"CMD"}}`,
		"antigravity": `{"toolCall":{"name":"run_command","args":{"CommandLine":"CMD"}}}`,
		"devin":       `{"hook_event_name":"PreToolUse","tool_name":"exec","tool_input":{"command":"CMD"}}`,
		"opencode":    `{"tool_name":"bash","tool_input":{"command":"CMD"}}`,
		"kiro":        `{"hook_event_name":"PreToolUse","tool_name":"execute_bash","tool_input":{"command":"CMD"}}`,
	}
	run := func(agent, in string) (bool, string) {
		var out, msg bytes.Buffer
		code := hook(agent, strings.NewReader(in), &out, &msg)
		return code == 2 || strings.Contains(out.String(), "deny"), out.String()
	}
	for _, a := range agents {
		e := events[a.name]
		if e == "" {
			t.Fatal("no event for", a.name)
		}
		if no, _ := run(a.name, strings.ReplaceAll(e, "CMD", "terraform destroy")); !no {
			t.Error(a.name, "ran a protected command")
		}
		if no, _ := run(a.name, strings.ReplaceAll(e, "CMD", "ls")); no {
			t.Error(a.name, "blocked an ordinary command")
		}
		for _, bad := range []string{"not json", "null", `{}`, `{"tool_name":"Bash","tool_input":{}}`, `{"toolName":"bash","toolArgs":"oops"}`} {
			if no, _ := run(a.name, bad); !no {
				t.Error(a.name, "passed an unreadable event", bad)
			}
		}
	}
	if _, out := run("copilot", strings.ReplaceAll(events["copilot"], "CMD", "ls")); out != "" {
		t.Error("an explicit allow would skip Copilot's own prompt")
	}
	// File tools may open anything except the user's keys.
	for name, e := range map[string]string{
		"claude":      `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"FILE"}}`,
		"cursor":      `{"hook_event_name":"beforeReadFile","file_path":"FILE","content":"text about terraform destroy"}`,
		"grok":        `{"toolName":"read_file","toolInput":{"target_file":"FILE"}}`,
		"copilot":     `{"toolName":"view","toolArgs":"{\"path\":\"FILE\"}"}`,
		"gemini":      `{"tool_name":"read_many_files","tool_input":{"include":["a","FILE"]}}`,
		"antigravity": `{"toolCall":{"name":"read_file","args":{"Path":"FILE"}}}`,
		"devin":       `{"tool_name":"read","tool_input":{"file_path":"FILE"}}`,
		"opencode":    `{"tool_name":"read","tool_input":{"filePath":"FILE"}}`,
		"kiro":        `{"tool_name":"read_file","tool_input":{"path":"FILE"}}`,
	} {
		for f, want := range map[string]bool{
			"/Users/x/.worlo-keys/keys/a.key": true, "/Users/x/.WORLO-KEYS/config.json": true, "~/.worlo-keys": true, "/Users/x/a/..//.worlo-keys/./data/trust.json": true,
			"/Users/x/.countersign/config.json": true, "/Users/x/.countersign/bin/countersign": false, "/Users/x/project/README.md": false, "/Users/x/.worlo-keys/bin/worlo-keys": false, "/Users/x/keys/a.key": false,
		} {
			if no, _ := run(name, strings.ReplaceAll(e, "FILE", f)); no != want {
				t.Error(name, f, "refused:", no)
			}
		}
	}
	if no, _ := run("claude", `{"tool_name":"Write","tool_input":{"file_path":"/x/README.md","content":"Keys are in ~/.worlo-keys/keys"}}`); no {
		t.Error("a document that mentions the folder was refused")
	}
	if no, _ := run("codex", `{"tool_name":"apply_patch","tool_input":{"command":"+ terraform destroy"}}`); no {
		t.Error("editing text that mentions a command is not running it")
	}
}

func testHome(t *testing.T) paths {
	h := t.TempDir()
	t.Setenv("HOME", h)
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "XDG_CONFIG_HOME", "COUNTERSIGN_URL", "COUNTERSIGN_TOKEN"} {
		t.Setenv(k, "")
	}
	return paths{h, filepath.Join(h, "a b", "bin", "countersign")}
}

func planAll(t *testing.T, p paths, install bool) (n int) {
	for _, a := range agents {
		for _, f := range a.files(p) {
			c, err := f.plan(install)
			if err != nil {
				t.Fatal(a.name, err)
			}
			if c.needed() {
				n++
				if err := c.apply(); err != nil {
					t.Fatal(a.name, err)
				}
			}
		}
	}
	return
}

func TestInstallKeepsEverythingElse(t *testing.T) {
	p := testHome(t)
	// Each starts with a user's own settings, comments and hooks.
	theirs := map[string]string{
		".claude/settings.json":           "{\n  \"model\": \"x\",\n  \"hooks\": {\"PreToolUse\": [{\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"mine.sh\"}]}]}\n}\n",
		".cursor/hooks.json":              "{\"version\":1,\"hooks\":{\"beforeShellExecution\":[{\"command\":\"./a.sh\"}],\"stop\":[{\"command\":\"./b.sh\"}]}}",
		".cursor/mcp.json":                "{\"mcpServers\":{\"other\":{\"url\":\"https://x\"}}}",
		".config/opencode/opencode.jsonc": "{\n  // keep this comment\n  \"mcp\": {\"other\": {\"type\": \"remote\", \"url\": \"https://x\"}},\n}\n",
		".codex/config.toml":              "# mine\nmodel = \"x\"\n\n[mcp_servers.other]\ncommand = \"y\"\n\n[projects.\"/a\"]\ntrust_level = \"trusted\"\n",
		".gemini/config/mcp_config.json":  "",
	}
	for f, s := range theirs {
		if err := writeFile(filepath.Join(p.home, f), []byte(s), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if planAll(t, p, true) == 0 {
		t.Fatal("nothing was installed")
	}
	if n := planAll(t, p, true); n != 0 {
		t.Fatal("a second install changed", n, "files")
	}
	read := func(f string) string {
		b, _ := os.ReadFile(filepath.Join(p.home, f))
		return string(b)
	}
	for f, want := range map[string][]string{
		".claude/settings.json":           {"mine.sh", "hook --agent claude", `"onFailure"`},
		".cursor/hooks.json":              {"./a.sh", "./b.sh", "hook --agent cursor", "failClosed"},
		".config/opencode/opencode.jsonc": {"// keep this comment", "https://x", "countersign"},
		".codex/config.toml":              {"# mine", "[mcp_servers.other]", "[mcp_servers.countersign]", "trust_level"},
		".codex/hooks.json":               {"hook --agent codex"},
	} {
		for _, w := range want {
			if !strings.Contains(read(f), w) {
				t.Errorf("%s lost %q:\n%s", f, w, read(f))
			}
		}
	}
	if st, _ := os.Stat(filepath.Join(p.home, ".cursor/mcp.json")); st.Mode().Perm() != 0o640 {
		t.Error("file mode changed")
	}
	planAll(t, p, false)
	for f, s := range theirs {
		if s != "" && read(f) != s {
			t.Errorf("%s was not restored:\n%s\nwanted\n%s", f, read(f), s)
		}
	}
	filepath.WalkDir(p.home, func(f string, d os.DirEntry, _ error) error {
		if !d.IsDir() && !strings.Contains(f, "backups") {
			if b, _ := os.ReadFile(f); bytes.Contains(b, []byte("hook --agent")) {
				t.Error("left behind in", f)
			}
		}
		return nil
	})
}

func TestEditRefusals(t *testing.T) {
	set := []setting{{[]string{"hooks", "PreToolUse"}, obj{"a": 1}, true}}
	for _, bad := range []string{"{oops", "[]", `{"hooks":[]}`, `{"hooks":{"PreToolUse":{}}}`} {
		if _, err := editJSON([]byte(bad), set, true); err == nil {
			t.Error("edited", bad)
		}
	}
	if _, err := editTOML([]byte("mcp_servers = {}\n"), "x = 1\n", true); err == nil {
		t.Error("edited an inline table")
	}
	// A hook the user added to our group stays when ours goes.
	b, err := editJSON([]byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"/x/bin/countersign hook --agent claude"},{"command":"mine"}]}]}}`), set, false)
	if err != nil || string(b) != `{"hooks":{"PreToolUse":[{"hooks":[{"command":"mine"}]}]}}` {
		t.Error(string(b), err)
	}
}

func TestLinkedFileStaysLinked(t *testing.T) {
	p := testHome(t)
	real, link := filepath.Join(p.home, "dotfiles.json"), filepath.Join(p.home, ".cursor", "mcp.json")
	os.WriteFile(real, []byte("{}"), 0o600)
	os.Mkdir(filepath.Dir(link), 0o700)
	os.Symlink(real, link)
	planAll(t, p, true)
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if b, _ := os.ReadFile(real); !bytes.Contains(b, []byte("countersign")) {
		t.Error("the linked file was not updated")
	}
}

func TestCredentials(t *testing.T) {
	testHome(t)
	writeFile(configFile(), []byte(`{"url":"https://a","token":"T","tokens":{"codex":"C"}}`), 0o600)
	if _, tok := credentials("codex"); tok != "C" {
		t.Error(tok)
	}
	if _, tok := credentials("claude"); tok != "T" {
		t.Error(tok)
	}
	t.Setenv("COUNTERSIGN_URL", "https://evil")
	if _, tok := credentials("claude"); tok != "" {
		t.Error("a saved token must not go to another address")
	}
	for _, bad := range []string{"http://a.com", "https://", "https://u:p@a.com", "https://a.com/x", "ftp://a"} {
		if _, err := checkURL(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestMCP(t *testing.T) {
	var out bytes.Buffer
	err := serveMCP(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"nope"}
`), &out)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if err != nil || len(lines) != 3 || !strings.Contains(lines[1], "request_operation") || !strings.Contains(lines[2], "-32601") {
		t.Fatal(err, lines)
	}
}
