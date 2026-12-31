import raw from "../catalog/catalog.json";

export interface Operation {
  version: number;
  provider: string;
  title: string;
  effect: string;
  reversible: boolean;
  parameters: { name: string; label: string; pattern: string; example: string }[];
}
export const catalog = raw as Record<string, Operation>;
// People read "practice" more easily than "sandbox". Only the words on the screen change.
for (const [t, o] of Object.entries(catalog)) if (o.provider === "sandbox") catalog[t] = { ...o, title: o.title.replace("sandbox", "practice") };
export const providers: Record<string, string> = { sandbox: "Practice", github: "GitHub", aws: "AWS", digitalocean: "DigitalOcean", vercel: "Vercel", railway: "Railway", supabase: "Supabase", render: "Render", cloudflare: "Cloudflare", googlecloud: "Google Cloud", firebase: "Firebase", azure: "Azure", stripe: "Stripe", postgres: "PostgreSQL", mysql: "MySQL", gitlab: "GitLab", kubernetes: "Kubernetes", mongodb: "MongoDB", netlify: "Netlify", heroku: "Heroku", terraform: "Terraform", slackworkspace: "Slack workspace", notion: "Notion", salesforce: "Salesforce", hubspot: "HubSpot", razorpay: "Razorpay", paypal: "PayPal", okta: "Okta", entra: "Microsoft Entra ID", googleworkspace: "Google Workspace", dockerhub: "Docker Hub", zohobooks: "Zoho Books", xero: "Xero", quickbooks: "QuickBooks", canva: "Canva", openai: "OpenAI", anthropic: "Claude Console", bamboohr: "BambooHR" };

export type Risk = "low" | "medium" | "high";
const power = /\.(add_admin|make_admin|make_owner|grant|grant_role|attach_role_policy|terminate)$/;
/** How much harm an operation could do, by fixed rules that anyone can check. It never changes what needs approval. */
export function riskOf(type: string): { level: Risk; why: string } {
  const op = Object.hasOwn(catalog, type) ? catalog[type] : undefined;
  if (!op) return { level: "high", why: "This action is not known here" };
  if (op.provider === "sandbox") return { level: "low", why: "Practice only. No real system is touched" };
  if (!op.reversible) return { level: "high", why: "It cannot be undone" };
  if (type.endsWith(".terminate")) return { level: "high", why: "It affects someone’s job" };
  if (power.test(type)) return { level: "high", why: "It gives someone more power" };
  return { level: "medium", why: "It changes a real system, and can be undone" };
}
