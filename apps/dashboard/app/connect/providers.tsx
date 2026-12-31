"use client";
import Link from "next/link";
import { Fragment, useState, type ReactNode } from "react";
import { catalog } from "@countersign/web/catalog";
import { business } from "./business";
import { hosts } from "./hosts";
import { more } from "./more";
import { books } from "./books";
import { company } from "./company";
import { people } from "./people";
import type { Status } from "./parts";
import { accountsOf, Command, Connected, Field, keysTool, NeedsComputer, Problems, Step, Steps, Top, useHost } from "./parts";

interface Ask { label: string; example: string; pattern: RegExp; bad: string }

export interface Provider {
  id: string; name: string; logos: string[]; text: string;
  reach: string; // what one key can touch
  after: string; warn?: string;
  // How to make the key: a page with a form to fill in, or commands to run.
  page?: [string, string]; open?: ReactNode; fill?: [string, string][];
  intro?: [string, string, string, string?]; make?: (scope: string) => [string, string][];
  only?: boolean; // the scope is enough, with no name to choose
  extra?: Ask[]; // more values the connect command needs
  file?: (scope: string) => string; // the key is a file, not something to paste
  pipe?: string; // a command that prints the key, to send straight to the program
  around?: string; // another way past approval that only this system has
  back?: boolean; // the sign-in returns to this site
  give?: string; // what to paste
  proven?: string; // what it was really tested on
  scope?: Ask & { where: string };
  find: ReactNode; test: string; cli?: [string, string]; problems: [string, string][];
}

export const providers: Provider[] = [
  { id: "digitalocean", name: "DigitalOcean", logos: ["digitalocean"], text: "Shutting down or deleting a server or database",
    reach: "One key reaches every server and database cluster in the DigitalOcean team you create it in.",
    warn: "If Worlo itself runs on a server in this team, an approved request could shut down or delete that server too. Read the name before you approve.",
    page: ["DigitalOcean’s token page", "https://cloud.digitalocean.com/account/api/tokens"], open: <>choose <b>Generate New Token</b></>,
    fill: [["Token name", "countersign"], ["Expiration", "30 days"], ["Scopes", "Custom Scopes. For droplet choose read, update and delete. For database choose read and delete. DigitalOcean may add others that these need."]],
    after: "Choose Generate Token and copy it. It is shown once. The scopes cannot be changed later, so make a new token if you miss one.",
    find: <>In DigitalOcean, open the server or database. The ID is in the page’s address. With DigitalOcean’s command line, this lists servers with their IDs:</>, cli: ["doctl compute droplet list", "doctl auth list"],
    test: "Create the smallest server you can, ask to shut it down, and approve it. DigitalOcean charges for it until you delete it.",
    problems: [["DigitalOcean answered 403", "The key lacks a scope. Make a new one with all five."]] },
  { id: "vercel", name: "Vercel", logos: ["vercel"], text: "Pausing or deleting a project",
    reach: "A key can be limited to one project. Connect each project separately.",
    page: ["Vercel’s token page", "https://vercel.com/account/settings/tokens"], open: <>and start a new token</>,
    fill: [["Token name", "countersign"], ["Scope", "Choose the team, then the one project. Do not choose Full Account."], ["Expiration", "30 days"]],
    after: "Choose Create and copy it. It is shown once.",
    find: <>In Vercel, open the project, then <b>Settings</b>, then <b>General</b>, and copy the <b>Project ID</b>. It starts with <code>prj_</code>.</>, cli: ["", "vercel whoami"],
    test: "Ask to pause a test project and approve it. Then resume it in the project’s settings in Vercel.",
    problems: [["Vercel answered 403", "The key is wrong, has expired, or is limited to another project."]] },
  { id: "railway", name: "Railway", logos: ["railway"], text: "Deleting a service",
    reach: "A project token reaches one environment of one project, such as staging.",
    page: ["your Railway dashboard", "https://railway.com/dashboard"], open: <>open the project, then <b>Settings</b>, then <b>Tokens</b></>,
    fill: [["Name", "countersign"], ["Environment", "The one environment you want to protect. Start with a test one."]],
    after: "Create the token and copy it. Use a project token, not an account or workspace token, which reach far more. It has no end date, so replace it every 90 days.",
    find: <>In Railway, open the service. In the page’s address, the ID is the part after <code>/service/</code>.</>, cli: ["", "railway whoami"],
    test: "Add an empty test service to the environment and ask to delete it. This needs two approvers.",
    problems: [["Railway refused: Project Token not found", "You pasted another kind of token, or it was deleted. Create it inside the project’s settings."],
      ["The result is unknown", "Railway reported an error but did not say whether the service was deleted. Look in Railway before you ask again."]] },
  { id: "supabase", name: "Supabase", logos: ["supabase"], text: "Deleting a project with its database",
    reach: "Each connection covers one project. Requests for any other project are refused on your computer.",
    scope: { label: "Project ID", example: "abcdefghijklmnopqrst", pattern: /^[a-z]{20}$/, bad: "It has 20 small letters.", where: "In Supabase, open the project, then Project Settings, then General, and copy the Project ID." },
    page: ["Supabase’s access token page", "https://supabase.com/dashboard/account/tokens"], open: <>and generate a new token. Choose a scoped one, not a legacy one, which can do everything you can</>,
    fill: [["Name", "countersign"], ["Expires", "30 days"], ["Projects", "Only this project"], ["Permissions", "Project settings: Read and write. Leave the rest off."]],
    after: "Create the token and copy it. It is shown once.",
    find: <>Use the same Project ID as in step 1.</>, cli: ["", "supabase projects list"],
    test: "Use an empty test project. Deleting it cannot be undone and needs two approvers.",
    problems: [["Supabase answered 403", "The key does not cover this project, or lacks the Project settings permission."]] },
  { id: "render", name: "Render", logos: ["render"], text: "Suspending or deleting a service or database",
    reach: "One key reaches every service and database in the workspace you choose.",
    page: ["Render’s account settings", "https://dashboard.render.com/u/settings?add-api-key"], open: <>choose <b>Create API key</b></>,
    fill: [["Name", "countersign"], ["Workspace", "The one workspace you want to protect"], ["Permissions", "Choose Clear all. Then set Services to Read & write, and Postgres instances to Read & write."]],
    after: "Choose Generate API key and copy it. It is shown once. Replace it every 90 days.",
    find: <>In Render, open the service or database. The ID is in the page’s address and starts with <code>srv-</code>, <code>crn-</code> or <code>dpg-</code>.</>, cli: ["", "render whoami"],
    test: "Ask to suspend a test service and approve it. Then resume it in Render.",
    problems: [["Render answered 403", "The key lacks a permission. Make a new one with both set to Read & write."]] },
  { id: "cloudflare", name: "Cloudflare", logos: ["cloudflare"], text: "Deleting a DNS record or a whole domain",
    reach: "Each connection covers one domain.",
    scope: { label: "Zone ID", example: "32 letters and numbers", pattern: /^[0-9a-f]{32}$/, bad: "It has 32 characters, 0 to 9 and a to f.", where: "In Cloudflare, open the domain. The Zone ID is on its Overview page." },
    page: ["Cloudflare’s API tokens page", "https://dash.cloudflare.com/profile/api-tokens"], open: <>choose <b>Create token</b>, then start from scratch with a zone policy</>,
    fill: [["Token name", "countersign"], ["Zone", "Only this domain"], ["Permission", "DNS, with the level that allows changes. To also remove the domain through Worlo, add Zone with the level that allows changes."], ["Token expiration", "30 days"]],
    after: "Choose Continue to summary, then Create token, and copy it. It is shown once.",
    find: <>Use the record’s full name, such as <code>old.example.com</code>, and its type. If two records share both, the request is refused, because it would not be clear which one you mean.</>,
    test: "Add a TXT record called countersign-test, ask to delete it, and approve it.",
    problems: [["Cloudflare answered 400", "The key is wrong or incomplete. Create a new one and run the command again."], ["Cloudflare answered 403", "The key does not cover this domain, or cannot change DNS."], ["More than one item matches", "Several records share this name and type. Delete the right one in Cloudflare."]] },
  ...more, ...hosts, ...business, ...people, ...books, ...company,
];

const database = (p: Provider) => ["postgres", "mysql", "mongodb"].includes(p.id);

export function ProviderGuide({ p, s }: { p: Provider; s: Status }) {
  const { origin } = useHost();
  const [name, setName] = useState(""), [scope, setScope] = useState(""), [extra, setExtra] = useState<string[]>([]);
  const pattern = /^[a-z0-9][a-z0-9-]{0,39}$/, okScope = !p.scope || p.scope.pattern.test(scope), okName = !!p.only || pattern.test(name);
  const okExtra = (p.extra ?? []).every((x, i) => x.pattern.test(extra[i] ?? "")), ready = okName && okScope && okExtra;
  const shown = p.scope && okScope ? scope : "ID";
  const args = [p.id, ...(p.only ? [] : [okName ? name : "NAME"]), ...(p.scope ? [shown] : []), ...(p.extra ?? []).map((x, i) => x.pattern.test(extra[i] ?? "") ? extra[i] : x.label.split(",")[0]!.toUpperCase())].join(" ");
  const script = `${keysTool} connect ${args}`, file = p.file?.(shown);
  const ops = Object.values(catalog).filter((o) => o.provider === p.id), solo = ops.some((o) => o.reversible);
  const on = accountsOf(s, p.id).length > 0, what = database(p) ? "login" : "key", thing = p.id === "mongodb" ? "collection" : "table";
  return <Top name={p.name} logos={p.logos} status={on ? <span className="green">Connected</span> : <span className="quiet">Not connected</span>}>
    <p>{p.reach} Your own computer holds the {what} and uses it only for these operations:</p>
    <div className="scroll"><table><thead><tr><th>Operation</th><th>What it does</th><th>Approvers needed</th></tr></thead><tbody>
      {ops.map((o) => <tr key={o.title}><td>{o.title}</td><td>{o.effect}</td><td className="num">{o.reversible ? "1" : "2"}</td></tr>)}</tbody></table></div>
    {p.warn && <p className="amber">{p.warn}</p>}
    <p className="amber">{p.proven ?? `This follows ${p.name}’s documentation and has not been used with a real ${p.name} key yet.`} Try it on something you can lose.</p>
    <Connected s={s} provider={p.id} />
    <Steps>
      <Step title={p.scope ? "Choose what to connect" : "Choose a short name"}>
        {!p.only && <Field label="Name for this connection" example="shop-test" pattern={pattern} bad="Use small letters, numbers and dashes." value={name} set={setName} />}
        {p.scope && <><p>{p.scope.where}</p><Field {...p.scope} value={scope} set={setScope} /></>}</Step>
      <Step title={`Create a ${what} in ${p.name}`}>
        {p.page && <p>Open <a href={p.page[1]} target="_blank" rel="noreferrer">{p.page[0]}</a>, {p.open}. Fill it in like this:</p>}
        {p.intro && <p>{p.intro[0]}{p.intro[1] ? <a href={p.intro[2]} target="_blank" rel="noreferrer">{p.intro[1]}</a> : p.intro[3] && <code>{p.intro[3]}</code>}{p.intro[1] && p.intro[3]}.</p>}
        {p.fill && <dl>{p.fill.map(([k, v]) => <div className="pair" key={k}><dt>{k}</dt><dd>{v}</dd></div>)}{p.back && <div className="pair"><dt>Redirect URL</dt><dd>{origin}/connect/</dd></div>}</dl>}
        {p.make?.(shown).map(([text, command]) => <Fragment key={text}><p>{text}</p><Command ready={okScope}>{command}</Command></Fragment>)}
        {p.after && <p>{p.after}</p>}</Step>
      <Step title={`Give the ${what} to your own computer`}><NeedsComputer s={s} />
        {p.extra?.map((x, i) => <Field key={x.label} {...x} value={extra[i] ?? ""} set={(v) => setExtra((old) => { const n = [...old]; n[i] = v; return n; })} />)}
        {p.pipe ? <><p>Run this on the computer that holds your keys, with <code>kubectl</code> set up for this cluster. It reads the key from the cluster and saves no other copy.</p>
          <Command ready={ready}>{`${p.pipe} | ${script}`}</Command></>
          : file ? <><p>Run this on the computer that holds your keys, in the folder with the key file. Never put the file in a chat or a repository.</p>
          <Command ready={ready}>{`${script} < ${file}`}</Command><p>When it says “Connected”, delete the file you downloaded:</p><Command ready={ready}>{`rm ${file}`}</Command></>
          : <><p>Run this in a terminal on the computer that holds your keys{p.give ? "" : " and paste the key when asked"}. Nothing shows while you paste. Never put the {what} in a chat or on this page.</p>
            <Command ready={ready}>{script}</Command>{p.give && <p>{p.give}</p>}</>}
        <p>It tests the {what} before saving it. If the test fails, nothing changes. The {what} stays on that computer.{p.back && <> Your browser returns here with a code that works once, for a few minutes, and only together with the secret on your computer.</>}</p></Step>
      <Step title={database(p) ? `Find the ${thing}’s name` : "Find the ID to use in requests"}><p>{p.find}</p>{p.cli?.[0] && <Command>{p.cli[0]}</Command>}</Step>
      <Step title="Test it"><p>{p.test} Ask through a connected coding agent, or under <Link href="/new/">New request</Link>. Nobody can approve their own request.</p>
        {!solo && <p>With one approver this cannot run. <Link href="/connect/approvers/">Add a second approver</Link> first.</p>}</Step>
      <Step title="Close the other ways in"><p>Approval only protects {p.name} if nobody can go around it. {database(p) ? "Give agents and apps logins that cannot empty or delete data, and look for old passwords in environment files." : <>On computers where agents run, sign out of its command line and remove its keys. {p.cli ? "This shows whether one is signed in:" : "Look for keys in environment files and scripts."}</>}</p>{p.cli && <Command>{p.cli[1]}</Command>}{p.around && <p>{p.around}</p>}</Step>
      <Step title={database(p) ? "Change the password now and then" : "Before the key ends"}><p>{database(p) ? "Set a new password in the database and run the command in step 3 again with the same name."
        : `Create a new key and run the command in step 3 again${p.only ? "" : " with the same name"}. It replaces the old one. Then delete the old key.`}</p></Step>
    </Steps>
    <Problems rows={[...(noCode.includes(p.id) ? [] : [[`${p.name} answered 401`, "The key is wrong or has ended. Create a new one and run the command again."] as [string, string]]), ...p.problems,
      ["This computer has not joined yet", "Follow the guide called Your computer first. Then run the command on that same computer."]]} />
  </Top>;
}

// These report a wrong key in another way, which their own list explains.
const noCode = ["railway", "vercel", "googlecloud", "firebase", "azure", "postgres", "mysql", "mongodb", "slackworkspace", "salesforce", "paypal", "entra", "googleworkspace", "dockerhub", "xero", "quickbooks", "canva", "anthropic"];
