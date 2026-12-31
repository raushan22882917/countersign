# Worlo

Approve an exact operation before it runs. People and AI agents ask; someone else signs with a passkey; a separate executor checks the signature and performs only that operation.

The product was first called Countersign. The command, the folders on the server and the identifiers inside signatures keep that word, because changing them would break approvals, passkeys and agents that are already set up.

## How it fits together

| Folder | What it is | Holds secrets? |
|---|---|---|
| `packages/core` | The signing rules: canonical JSON, digest, passkey checks, authorization | No |
| `packages/catalog` | The fixed list of operations, shared by every part | No |
| `packages/web` | The browser's copy of the signing rules | No |
| `services/control` | Control server: requests, policy, evidence. Cannot create an approval | Sessions only |
| `services/executor` | Runs operations after checking signatures against keys its operator accepted. Runs on the user's own computer as `worlo-keys`; the server's copy only practises | Provider credentials, on the user's computer only |
| `services/pageserver` | Serves the approval page, apart from the control server | No |
| `services/cli` | Command line, setup, hook and MCP server for coding agents | Agent token |
| `apps/dashboard` | Next.js dashboard, exported as static files | No |
| `apps/approver` | The approval page | No |
| `policies` | Cedar policy: what may be requested and how many approvals it needs | No |

A request moves through: preparing (executor reads the target) → pending → approved → executing → succeeded, failed or unknown. It can also be denied, cancelled or expired. A timeout only denies, unless an administrator chose in Settings to also pause whoever asked. An emergency stop cancels every open request, and the server refuses new ones and permits until it is ended.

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

Logos in `apps/dashboard/public/logos` come from `@lobehub/icons-static-svg` (MIT), `simple-icons` (CC0) and `@iconify-json/logos` (CC0), and the BambooHR icon from its own site. They remain trademarks of their owners.

## Agent keys and the key gate

A setup code from the dashboard gives each coding agent a key of its own, made on that computer. The server learns only a hash of it and the public half of a renewal key. Agent safety in the dashboard can then stop every old key at once or on a schedule (each agent makes a new one the next time it is used), limit an agent, or freeze it. If two copies of a renewal key are used, the agent is frozen and an incident opens.

`worlo-keys gate` lets a bot use a provider without having its key. The gate listens only on that computer, checks each call against the bot's allowed paths, daily calls and daily money, then adds the real key. It never deletes, closes when it cannot hear from the server for 10 minutes, and keeps its log on that computer. It supports OpenAI, Anthropic, Gemini, Stripe (restricted keys only), GitHub and Notion.

Limits to know: a bot that runs as the same user can read the real key from its file; AI use is limited by calls, not cost; the real key is still made and deleted at the provider by a person.

## Phone app

The dashboard shows what is waiting, two weeks of activity, each request's recorded steps, the policy in plain words with a way to try it, and every signed-in device. Changing who has access needs a passkey used in the last 10 minutes. A dashboard session ends after 12 hours, or 2 hours without use. The policy is shown there but edited only on the server, so a stolen administrator session cannot lower it.

Visitors who are not signed in see the front page at `/welcome/`, then `/signin/`. `/security/`, `/privacy/` and `/status/` are open to everyone. Keep the first two true when the product changes. The list of systems on it comes from `packages/catalog`, so it always matches what can be requested.

The approval page installs as an app from Safari on iPhone or Chrome on Android. Set it up from Phone app in the dashboard. Notifications use Web Push and say only which operation and account are waiting; the app shows the request again from its signed envelope before a passkey is used. It keeps no offline copy.

## Not built yet

- Company sign-in (Google Workspace, Entra ID, Okta). Sign-in uses invitations and passkeys.
- Gmail and other services that need an OAuth sign-in, in the key gate.
- Creating API keys, changing plans or billing details, and changing pay. Most services offer no way to do these for you, and a new key would have to be handed over safely.
- Keka. Its way to end employment needs type numbers its documentation does not explain.
- Browser extension, network gateway, and device health for phones and browsers.
- Terraform plans, AWS access keys, GitHub production deployments.
- Watch-only mode, and automatic tests for other ways into a connected account.
- Reading provider logs to spot protected operations that did not come through here.
- Device agent, and App Store or Play Store versions of the phone app.
- Several organisations on one server.
- An outside security review. Get one before protecting anything important.
