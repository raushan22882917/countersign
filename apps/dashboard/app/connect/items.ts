// Everything that can be connected. Agent names match "countersign setup NAME".
export interface AgentItem { id: string; name: string; logos: string[]; files: string[]; breaks: string; tested: boolean; extra?: string }
export const agents: AgentItem[] = [
  { id: "claude", name: "Claude Code", logos: ["claude"], files: ["~/.claude/settings.json", "Claude Code's own list of tools, through the claude command"], breaks: "blocked", tested: true },
  { id: "codex", name: "Codex", logos: ["codex"], files: ["~/.codex/hooks.json", "~/.codex/config.toml"], breaks: "run", tested: true, extra: "Open Codex, type /hooks, and trust the countersign hook. Codex ignores the hook until you do, and runs protected commands without asking." },
  { id: "cursor", name: "Cursor", logos: ["cursor"], files: ["~/.cursor/hooks.json", "~/.cursor/mcp.json"], breaks: "blocked", tested: false, extra: "If you use Cursor's command line, run: cursor-agent mcp enable countersign" },
  { id: "grok", name: "Grok Build", logos: ["grok"], files: ["~/.grok/hooks/countersign.json", "~/.grok/config.toml"], breaks: "blocked", tested: false },
  { id: "copilot", name: "GitHub Copilot CLI", logos: ["copilot"], files: ["~/.copilot/hooks/countersign.json", "~/.copilot/mcp-config.json"], breaks: "blocked, unless the hook takes longer than 10 seconds", tested: false },
  { id: "gemini", name: "Gemini CLI", logos: ["gemini"], files: ["~/.gemini/settings.json"], breaks: "run", tested: false },
  { id: "antigravity", name: "Antigravity", logos: ["antigravity"], files: ["~/.gemini/config/hooks.json", "~/.gemini/config/mcp_config.json"], breaks: "blocked", tested: false },
  { id: "devin", name: "Devin CLI and Windsurf", logos: ["devin", "windsurf"], files: ["~/.config/devin/config.json", "~/.config/devin/mcp_config.json"], breaks: "run", tested: false },
  { id: "opencode", name: "OpenCode", logos: ["opencode"], files: ["~/.config/opencode/plugins/countersign.js", "~/.config/opencode/opencode.json"], breaks: "blocked", tested: true },
  { id: "kiro", name: "Kiro", logos: ["kiro"], files: ["~/.kiro/hooks/countersign.json", "~/.kiro/settings/mcp.json"], breaks: "blocked", tested: false, extra: "Kiro CLI 3 needs nothing more. In the Kiro editor, copy ~/.kiro/hooks/countersign.json into the .kiro/hooks folder of each project." },
];
export const others = [
  { id: "phone", name: "Phone app", logos: ["apple", "android"], text: "Approve with your fingerprint or face" },
  { id: "computer", name: "Your computer", logos: ["computer"], text: "Keeps your keys and does the approved work" },
  { id: "slack", name: "Slack", logos: ["slack"], text: "A message in a channel for each new request" },
  { id: "github", name: "GitHub", logos: ["github"], text: "Deleting a repository, making it public, admin access" },
  { id: "aws", name: "AWS", logos: ["aws"], text: "Servers, databases, buckets, firewall and access" },
  { id: "approvers", name: "Approvers", logos: ["people"], text: "Choose who can say yes" },
];
// Guides for these are in providers.tsx, which cannot be read while pages are listed.
export const providerIds = ["digitalocean", "vercel", "railway", "supabase", "render", "cloudflare", "googlecloud", "firebase", "azure", "stripe", "postgres", "mysql", "mongodb", "kubernetes", "gitlab", "netlify", "heroku", "terraform", "slackworkspace", "notion", "salesforce", "hubspot", "razorpay", "paypal", "okta", "entra", "googleworkspace", "dockerhub", "zohobooks", "xero", "quickbooks", "canva", "openai", "anthropic", "bamboohr"];
export const ids = [...agents.map((x) => x.id), ...others.map((x) => x.id), ...providerIds];
