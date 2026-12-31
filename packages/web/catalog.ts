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
export const providers: Record<string, string> = { sandbox: "Sandbox", github: "GitHub", aws: "AWS", digitalocean: "DigitalOcean", vercel: "Vercel", railway: "Railway", supabase: "Supabase", render: "Render", cloudflare: "Cloudflare", googlecloud: "Google Cloud", firebase: "Firebase", azure: "Azure", stripe: "Stripe", postgres: "PostgreSQL", mysql: "MySQL", gitlab: "GitLab", kubernetes: "Kubernetes", mongodb: "MongoDB", netlify: "Netlify", heroku: "Heroku", terraform: "Terraform", slackworkspace: "Slack workspace", notion: "Notion", salesforce: "Salesforce", hubspot: "HubSpot", razorpay: "Razorpay", paypal: "PayPal", okta: "Okta", entra: "Microsoft Entra ID", googleworkspace: "Google Workspace", dockerhub: "Docker Hub", zohobooks: "Zoho Books", xero: "Xero", quickbooks: "QuickBooks", canva: "Canva" };
