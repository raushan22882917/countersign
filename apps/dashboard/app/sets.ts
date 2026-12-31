import { providers } from "@countersign/web/catalog";

/** Every system, in groups people would look under. */
export const sets: [string, string[]][] = [
  ["Code and deployment", ["github", "gitlab", "vercel", "netlify", "heroku", "railway", "render", "dockerhub", "terraform", "kubernetes"]],
  ["Cloud", ["aws", "googlecloud", "azure", "digitalocean", "firebase", "cloudflare"]],
  ["Databases", ["postgres", "mysql", "mongodb", "supabase"]],
  ["Payments and accounts", ["stripe", "razorpay", "paypal", "zohobooks", "xero", "quickbooks"]],
  ["People and access", ["okta", "entra", "googleworkspace", "slackworkspace", "bamboohr"]],
  ["Work tools", ["notion", "salesforce", "hubspot", "canva"]],
  ["AI", ["openai", "anthropic"]],
];
const placed = new Set(sets.flatMap(([, s]) => s)), rest = Object.keys(providers).filter((p) => p !== "sandbox" && !placed.has(p));
if (rest.length) sets.push(["More", rest]);
