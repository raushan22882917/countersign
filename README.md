# Countersign

Approve an exact operation before it runs. People and AI agents ask; someone else signs with a passkey; a separate executor checks the signature and performs only that operation.

"Countersign" is a working name.

## How it fits together

| Folder | What it is | Holds secrets? |
|---|---|---|
| `packages/core` | The signing rules: canonical JSON, digest, passkey checks, authorization | No |
| `packages/catalog` | The fixed list of operations, shared by every part | No |
| `packages/web` | The browser's copy of the signing rules | No |
| `services/control` | Control server: requests, policy, evidence. Cannot create an approval | Sessions only |
| `services/executor` | Runs operations after checking signatures against keys its operator accepted | Provider credentials |
| `services/pageserver` | Serves the approval page, apart from the control server | No |
| `services/cli` | Command line, setup, hook and MCP server for coding agents | Agent token |
| `apps/dashboard` | Next.js dashboard, exported as static files | No |
| `apps/approver` | The approval page | No |
| `policies` | Cedar policy: what may be requested and how many approvals it needs | No |

A request moves through: preparing (executor reads the target) → pending → approved → executing → succeeded, failed or unknown. It can also be denied, cancelled or expired. A timeout only denies; it never locks anyone out.

## Run the tests

```bash
go test ./packages/... ./services/...
```

```bash
pnpm install && pnpm typecheck && pnpm test
```

The end-to-end test needs an empty, throwaway PostgreSQL database:

```bash
go build -o bin/ ./services/... && TEST_DATABASE_URL=postgres://USER@localhost:5432/EMPTY_DB go test ./tests
```

## Deploy and operate

See [deploy/README.md](deploy/README.md).

## Connect coding agents

The dashboard's Connect page has a guide for each agent, and one command for all of them. `countersign setup` finds the agents, lists every file it will change, asks first and keeps a copy of each file in `~/.countersign/backups`. `countersign check` tests it and `countersign remove` undoes it.

Supported: Claude Code, Codex, Cursor, Grok Build, GitHub Copilot CLI, Gemini CLI, Antigravity, Devin CLI and Windsurf, OpenCode, Kiro. Claude Code, Codex and OpenCode were tested by running the real programs; the others follow their vendor's documented format. Codex ignores the hook until you trust it with `/hooks`.

Hooks guide an agent and are not a security boundary. Real protection comes from the agent having no credential that can do the operation.

Logos in `apps/dashboard/public/logos` come from `@lobehub/icons-static-svg` (MIT), `simple-icons` (CC0) and `@iconify-json/logos` (CC0). They remain trademarks of their owners.

## Phone app

The approval page installs as an app from Safari on iPhone or Chrome on Android. Set it up from Phone app in the dashboard. Notifications use Web Push and say only which operation and account are waiting; the app shows the request again from its signed envelope before a passkey is used. It keeps no offline copy.

## Not built yet

- Company sign-in (Google Workspace, Entra ID, Okta). Sign-in uses invitations and passkeys.
- Terraform plans, AWS access keys, GitHub production deployments.
- Watch-only mode, policy editing in the dashboard, and automatic tests for other ways into a connected account.
- Reading provider logs to spot protected operations that did not come through here.
- Device agent, and App Store or Play Store versions of the phone app.
- Several organisations on one server.
- An outside security review. Get one before protecting anything important.
