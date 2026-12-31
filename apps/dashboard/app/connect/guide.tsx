"use client";
import Link from "next/link";
import { useState, type ReactNode } from "react";
import { api, Loading, Secret, useAction, useApi, when } from "../lib";
import { useAccount } from "../shell";
import { Download } from "../agents/download";
import { agents, type AgentItem } from "./items";
import { accountsOf, Command, Connected, Field, Logo, Problems, Step, Steps, Top, useHost, useStatus, type Status } from "./parts";
import { ProviderGuide, providers } from "./providers";

const yes = (s: string) => <span className="green">{s}</span>, no = (s: string) => <span className="quiet">{s}</span>;

export function Guide({ id }: { id: string }) {
  const { data, error } = useStatus();
  if (!data) return <Loading error={error} />;
  const agent = agents.find((a) => a.id === id);
  if (agent) return <Agent a={agent} s={data} />;
  const provider = providers.find((p) => p.id === id);
  if (provider) return <ProviderGuide p={provider} s={data} />;
  if (id === "github") return <GitHub s={data} />;
  if (id === "aws") return <Aws s={data} />;
  if (id === "slack") return <Slack s={data} />;
  if (id === "phone") return <Phone />;
  return <Approvers s={data} />;
}

/** Makes a token for one agent without leaving the guide. */
function Token({ name }: { name: string }) {
  const { account } = useAccount();
  const people = useApi<{ principals: { id: string; name: string; kind: string; disabled: boolean }[] }>(account.me.is_admin ? "/v1/principals" : null);
  const { busy, run, note } = useAction();
  const [token, setToken] = useState("");
  if (!account.me.is_admin) return <p>Ask an administrator to create a token for you under People and agents.</p>;
  if (token) return <Secret title="Your token" value={token}>Keep this page open until step 2 asks for it. It is not shown again.</Secret>;
  return <form className="inline" onSubmit={(e) => {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    run(async () => setToken((await api<{ token: string }>("POST", "/v1/agents", { name: String(f.get("name")), owner: String(f.get("owner")) })).token));
  }}>
    <label>Name<input name="name" required maxLength={100} defaultValue={`${name} on my computer`} /></label>
    <label>Owner<select name="owner" required defaultValue=""><option value="" disabled>Choose a person</option>
      {people.data?.principals.filter((p) => p.kind === "person" && !p.disabled).map((p) => <option key={p.id} value={p.id}>{p.name}{p.id === account.me.id ? " (you)" : ""}</option>)}</select>
      <span className="hint">The owner can never approve this agent’s requests. If you will approve them, choose someone else.</span></label>
    <div className="row"><button className="main" disabled={busy}>Create token</button></div>{note}{people.error && <p className="error">{people.error.message}</p>}
  </form>;
}

function Agent({ a, s }: { a: AgentItem; s: Status }) {
  const seen = s.agents.find((x) => x.client === a.id);
  return <Top name={a.name} logos={a.logos} status={seen ? yes(`Connected, last heard ${when(seen.last_seen_at)}`) : no("Not heard from yet")}>
    <p>After this, {a.name} can ask for a protected operation, and is stopped when it tries to run a common one itself. It can never approve anything.</p>
    <Steps>
      <Step title="Create a token"><p>The token lets the agent ask. Giving each agent its own means you can lock one without stopping the others.</p><Token name={a.name} /></Step>
      <Step title="Run this on the computer where the agent works"><Download args={`--new-token ${a.id}`} />
        <p>It asks for the token, lists the files it will change, and waits for your yes. It keeps a copy of each file in <code>~/.countersign/backups</code>. For {a.name} it changes:</p>
        <ul>{a.files.map((f) => <li key={f}><code>{f}</code></li>)}</ul></Step>
      {a.extra && <Step title="One more step for this agent"><p>{a.extra}</p></Step>}
      <Step title={`Restart ${a.name}`}><p>Close it fully and open it again. It reads these settings only when it starts.</p></Step>
      <Step title="Check the connection"><Command>~/.countersign/bin/countersign check</Command><p>{a.name} should show as ready. This page then shows it as connected within 10 seconds.</p></Step>
      <Step title="Test that it is stopped"><p>Ask the agent to run this harmless command. It only prints words, but it looks like a protected one, so it must be blocked:</p>
        <Command>echo terraform destroy</Command><p>If the words are printed, the hook is not active. Repeat the steps above.</p></Step>
      <Step title="Test a request"><p>Send this to the agent, then approve it on your phone within five minutes. It only touches the practice system.</p>
        <Command>Use the countersign tools to list the operations. Then ask to delete the practice database reports-old in sandbox:demo. The reason is: testing the connection.</Command></Step>
    </Steps>
    <h2>Good to know</h2>
    <ul>
      <li>{a.tested ? "This was tested by running the real program." : "This follows the maker’s documentation. It has not been tested with the real program, so do not skip the two tests."}</li>
      <li>If the hook itself breaks, commands are {a.breaks}.</li>
      <li>The hook is a guide, not a wall: an agent can write a command in a way the hook does not recognise. A system is only protected when no key for it is on this computer.</li></ul>
    <Problems rows={[
      ["The token was not accepted", "Nothing was changed. Create a new token here and run the command again."],
      ["The agent says it has no countersign tools", `Restart ${a.name} fully, then run the check command.`],
      ["You cannot approve its request", "You own this agent. Create a token with a different owner."],
      ["You want to undo it", <Command key="c">{`~/.countersign/bin/countersign remove ${a.id}`}</Command>]]} />
  </Top>;
}

const state = (s: Status, p: string) => accountsOf(s, p).length ? yes("Connected") : no("Not connected");
const first = "The first time, ssh may ask you to confirm the server.";

function GitHub({ s }: { s: Status }) {
  const { ssh } = useHost();
  const [repo, setRepo] = useState("");
  const pattern = /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$/, ok = pattern.test(repo);
  return <Top name="GitHub" logos={["github"]} status={state(s, "github")}>
    <p>Connects one repository. Two operations then need approval: giving someone admin access, which needs one approver, and removing branch protection, which needs two.</p>
    <Connected s={s} provider="github" />
    <Steps>
      <Step title="Choose the repository"><p>Start with a test repository you do not mind changing. On GitHub’s free plan, protected branches only exist in public repositories.</p>
        <Field label="Repository" example="owner/name" pattern={pattern} bad="Write it as owner/name." value={repo} set={setRepo} /></Step>
      <Step title="Create a key on GitHub"><p>Open <a href="https://github.com/settings/personal-access-tokens/new" target="_blank" rel="noreferrer">GitHub’s new fine-grained token page</a>, signed in as someone with admin access to the repository. Fill it in like this:</p>
        <dl><dt>Token name</dt><dd>countersign</dd><dt>Resource owner</dt><dd>{ok ? repo.split("/")[0] : "The account that owns the repository"}</dd><dt>Expiration</dt><dd>30 days. A key without an end date is refused.</dd>
          <dt>Repository access</dt><dd>Only select repositories, then choose {ok ? repo.split("/")[1] : "the repository"}</dd><dt>Permissions</dt><dd>Under repository permissions, set Administration to Read and write. GitHub adds Metadata by itself. Leave the rest off.</dd></dl>
        <p>Choose <b>Generate token</b> and copy it. GitHub shows it once. An organisation may have to approve the key before it works.</p></Step>
      <Step title="Give the key to your server"><p>Run this in a terminal and paste the key when asked. Nothing shows while you paste. Never put the key in a chat or on this page.</p>
        <Command ready={ok}>{`ssh -t root@${ssh} /opt/countersign/connect.sh github ${ok ? repo : "OWNER/REPO"}`}</Command>
        <p>It tests the key with GitHub and ends with “Connected”. If a test fails, your old settings stay. {first}</p></Step>
      <Step title="Test it"><p>Ask a connected coding agent to use Countersign to add a second GitHub account you own as an admin of this repository. Then approve it on your phone. A person can ask too, under <Link href="/new/">New request</Link>, but cannot approve their own request. GitHub then sends an invitation, which you can cancel in the repository’s Collaborators settings.</p></Step>
      <Step title="Close the other ways in"><p>Approval only protects the repository if nobody can go around it. Remove admin access from people and keys that do not need it. On computers where agents run, sign out of <code>gh</code> or give it a login without admin access. This shows who it is signed in as:</p><Command>gh auth status</Command></Step>
      <Step title="Before the key expires"><p>Create a new key with the same settings and run the command in step 3 again. It replaces the old one.</p></Step>
    </Steps>
    <Problems rows={[
      ["GitHub answered 404", "The key cannot see this repository. Check the owner, and the repository chosen under Repository access."],
      ["The key lacks the Administration permission", "Edit the key on GitHub, set Administration to Read and write, and run the command again."],
      ["Use a fine-grained key", "You made a classic key, which can reach all your repositories. Make a fine-grained one."],
      ["Removing branch protection never starts", "It needs two different approvers, and neither can be the person who asked."]]} />
  </Top>;
}

const ops = [["bucket", "Delete an empty S3 bucket"], ["database", "Delete an RDS database, after a final snapshot"], ["role", "Give an IAM role more permissions"]] as const;
function policy(on: Set<string>, account: string) {
  const st: object[] = [], add = (Sid: string, Action: string[], Resource = "*") => st.push({ Sid, Effect: "Allow", Action, Resource });
  if (on.has("bucket")) add("Buckets", ["s3:ListBucket", "s3:ListBucketVersions", "s3:GetBucketVersioning", "s3:DeleteBucket"]);
  if (on.has("database")) add("Databases", ["rds:DescribeDBInstances", "rds:DeleteDBInstance", "rds:CreateDBSnapshot", "rds:AddTagsToResource"]);
  if (on.has("role")) { add("ReadRoles", ["iam:GetRole", "iam:GetPolicy"]); add("ChangeRoles", ["iam:AttachRolePolicy"], `arn:aws:iam::${account}:role/*`); }
  return JSON.stringify({ Version: "2012-10-17", Statement: st }, null, 2);
}

function Aws({ s }: { s: Status }) {
  const { ssh } = useHost();
  const [id, setId] = useState("");
  const [on, setOn] = useState(new Set<string>(["bucket"]));
  const pattern = /^[0-9]{12}$/, ready = pattern.test(id);
  return <Top name="AWS" logos={["aws"]} status={state(s, "aws")}>
    <p>Connects one AWS account through a user made only for Countersign. Deleting a bucket or database needs two approvers. Widening a role needs one, and attaching full administrator access is always refused.</p>
    <p className="amber">This has not been tested against a real AWS account yet. Use a test account first.</p>
    <Connected s={s} provider="aws" />
    <Steps>
      <Step title="Find your account number"><p>Sign in to the AWS console and open the menu at the top right.</p>
        <Field label="Account number" example="123456789012" pattern={pattern} bad="It has 12 digits, without dashes." value={id} set={setId} /></Step>
      <Step title="Choose what it may do"><fieldset>{ops.map(([v, l]) => <label className="check" key={v}><input type="checkbox" checked={on.has(v)} onChange={() => { const n = new Set(on); if (!n.delete(v)) n.add(v); setOn(n); }} />{l}</label>)}</fieldset>
        {on.has("role") && <p className="amber">Whoever holds this key could give any role full access. Turn this on only if you need it.</p>}</Step>
      <Step title="Create the policy"><p>In the AWS console, open <b>IAM</b>, then <b>Policies</b>, then <b>Create policy</b>. Choose <b>JSON</b>, replace what is there with this, and name it <code>countersign</code>.</p>
        <Command ready={ready && on.size > 0}>{policy(on, ready ? id : "ACCOUNT_NUMBER")}</Command></Step>
      <Step title="Create the user"><p>In IAM, open <b>Users</b>, then <b>Create user</b>. Name it <code>countersign</code> and do not give it console access. Choose <b>Attach policies directly</b> and pick the policy <code>countersign</code>.</p></Step>
      <Step title="Create its access key"><p>Open the user, then <b>Security credentials</b>, then <b>Create access key</b>, and choose <b>Other</b>. AWS shows the secret key once. Never create a key for the root user.</p></Step>
      <Step title="Give the key to your server"><p>Run this in a terminal. It asks for the access key ID and then the secret. Nothing shows while you paste.</p>
        <Command ready={ready}>{`ssh -t root@${ssh} /opt/countersign/connect.sh aws ${ready ? id : "ACCOUNT_NUMBER"}`}</Command>
        <p>It checks that the key works and belongs to this account. {first}</p></Step>
      <Step title="Test it"><p>Create an empty bucket, then ask to delete it under <Link href="/new/">New request</Link>. It needs two approvers who are not the person asking.</p></Step>
      <Step title="Close the other ways in"><p>Take the same permissions away from other people, roles and keys, above all those on computers where agents run. This shows which identity a computer uses:</p><Command>aws sts get-caller-identity</Command></Step>
      <Step title="Change the key regularly"><p>This key has no end date. Every 90 days, create a second one, run the command in step 6 again, then delete the old key in AWS.</p></Step>
    </Steps>
    <Problems rows={[
      ["The AWS credential belongs to a different account", "Check the account number, and which account you created the user in."],
      ["AWS refused: InvalidClientTokenId", "The access key ID is wrong or turned off. A new key can take a few seconds to work."],
      ["AWS refused: AccessDenied", "The policy does not allow this operation. Tick it in step 2 and update the policy in IAM."],
      ["The bucket is not empty", "Empty it first, including old versions. Countersign never deletes files."]]} />
  </Top>;
}

function Slack({ s }: { s: Status }) {
  const { ssh } = useHost();
  return <Top name="Slack" logos={["slack"]} status={s.slack ? yes("Connected") : no("Not connected")}>
    <p>Posts a message to one channel when a request needs approval. It names the operation and the account and links to the approval page. Nobody can approve inside Slack; that still takes a passkey.</p>
    <Steps>
      <Step title="Create a Slack app"><p>Open <a href="https://api.slack.com/apps" target="_blank" rel="noreferrer">Slack’s app page</a>, choose <b>Create New App</b>, then <b>From scratch</b>. Name it Countersign and pick your workspace. An administrator of the workspace may have to agree.</p></Step>
      <Step title="Turn on webhooks"><p>In the app’s settings, open <b>Incoming Webhooks</b> and turn on <b>Activate Incoming Webhooks</b>.</p></Step>
      <Step title="Choose the channel"><p>Choose <b>Add New Webhook to Workspace</b>, pick the channel and allow it. Everyone in that channel sees which operations are waiting. Copy the webhook address. Keep it secret: anyone who has it can post in the channel.</p></Step>
      <Step title="Give the address to your server"><p>Run this in a terminal and paste the address when asked. Nothing shows while you paste. {first}</p>
        <Command>{`ssh -t root@${ssh} /opt/countersign/connect.sh slack`}</Command></Step>
      <Step title="Check it"><p>A message saying Countersign is connected appears in your channel. After that, each new request posts one.</p></Step>
    </Steps>
    <Problems rows={[
      ["Slack answered 403 or 404", "The webhook was deleted or the channel archived. Add a new webhook and run the command again."],
      ["You want to disconnect it", <Command key="c">{`ssh -t root@${ssh} /opt/countersign/connect.sh remove slack`}</Command>]]} />
  </Top>;
}

function Phone() {
  const { account } = useAccount();
  return <Top name="Phone app" logos={["apple", "android"]} status={account.approval_keys.length ? yes("Set up") : no("Not set up")}>
    <p>The app installs from your browser, so it is not in an app store. You approve with your fingerprint or face.</p>
    {account.me.groups.length === 0 && <p className="amber">Your account is not in an approver group, so it cannot approve. Ask an administrator.</p>}
    <Steps>
      <Step title="Show the code"><p>Open <Link href="/phone/">Phone app</Link> on this computer and choose <b>Show code</b>. It works once, for 24 hours. Keep it private.</p></Step>
      <Step title="Scan it with your phone camera"><p>Open the link in Safari on iPhone, or in Chrome on Android. Other browsers may not be able to install the app.</p></Step>
      <Step title="Create the passkey"><p>Tap <b>Create passkey</b> and use your fingerprint or face. The page then shows a fingerprint of 64 letters and numbers. You need it for step 6.</p></Step>
      <Step title="Add the app to your home screen"><div className="two"><div><Logo names={["apple"]} /><p><b>iPhone.</b> In Safari, tap Share, then <b>Add to Home Screen</b>, then <b>Add</b>.</p></div>
        <div><Logo names={["android"]} /><p><b>Android.</b> In Chrome, open the menu, then tap <b>Add to Home screen</b> or <b>Install app</b>.</p></div></div></Step>
      <Step title="Turn on notifications"><p>Open the app from the home screen, not from the browser. Sign in, tap <b>Turn on notifications</b> and allow them. On iPhone this only works from the home screen.</p></Step>
      <Step title="Accept your key on the server"><p>Until this is done, your approvals do nothing. Follow <Link href="/connect/approvers/">the approvers guide</Link>.</p></Step>
      <Step title="Test it"><p>Ask a connected agent for a practice operation. Your phone should show a notification within a few seconds.</p></Step>
    </Steps>
    <Problems rows={[
      ["No notification arrives", "Open the app and check that notifications are on. Then check the phone’s own settings for Countersign, and any focus or silent mode."],
      ["The code no longer works", "It works once and for 24 hours. Show a new one."],
      ["You cannot approve a request", "You asked for it, or you own the agent that asked. Someone else must decide."],
      ["You lost the phone", "Ask whoever runs the server to remove your key from the trusted list. That takes effect at once."]]} />
  </Top>;
}

function Approvers({ s }: { s: Status }) {
  const { ssh } = useHost();
  const [fp, setFp] = useState(""), [name, setName] = useState("");
  const clean = fp.replace(/\s/g, "").toLowerCase(), okFp = /^[0-9a-f]{64}$/.test(clean), namePattern = /^[A-Za-z][A-Za-z0-9._-]{0,39}$/, okName = namePattern.test(name);
  const trusted = Math.max(0, ...s.executors.map((e) => e.trusted_keys)), shown = okFp ? clean : "FINGERPRINT";
  const trust = (args: string) => `ssh -t root@${ssh} 'cd /opt/countersign && docker compose exec countersign-executor /executor trust ${args}'`;
  return <Top name="Approvers" logos={["people"]} status={<span className={s.approvers > 1 ? "green" : "amber"}>{s.approvers} {s.approvers === 1 ? "person has" : "people have"} an approval passkey · {trusted} trusted {trusted === 1 ? "key" : "keys"}</span>}>
    <p>An approval only counts when the executor on your server trusts that person’s key. You accept keys on the server and not here, so nobody can add an approver by breaking into this dashboard.</p>
    <Steps>
      <Step title="Invite the person"><p>Under <Link href="/people/">People and agents</Link>, choose <b>Add person</b>, keep the group <code>approvers</code>, and send the link privately. Skip this for yourself.</p></Step>
      <Step title="They set up their phone"><p>They follow <Link href="/connect/phone/">the phone guide</Link>, which gives them a fingerprint of 64 letters and numbers.</p></Step>
      <Step title="Get the fingerprint from their screen"><p>Read it from their phone in person or on a video call. Do not take it from this dashboard or a chat message: checking it at the source is what makes this safe.</p>
        <Field label="Fingerprint from their phone" example="64 letters and numbers" pattern={/^[0-9a-fA-F\s]{64,90}$/} bad="It has 64 characters, 0 to 9 and a to f." value={fp} set={setFp} />
        <Field label="First name" example="Priya" pattern={namePattern} bad="Use English letters and numbers, without spaces." value={name} set={setName} /></Step>
      <Step title="Accept the key on the server"><Command ready={okFp && okName}>{trust(`add --fingerprint ${shown} --name ${okName ? name : "NAME"} --groups approvers`)}</Command>
        <p>Before you press Enter, compare the fingerprint in the terminal with their phone once more. {first}</p></Step>
      <Step title="Check the list"><Command>{trust("list")}</Command></Step>
    </Steps>
    <h2>Why two people</h2>
    <p>Operations that cannot be undone need two approvals, and nobody can approve their own request or one from an agent they own. Unlocking a locked account also takes two administrators. With one person, all of those stay blocked.</p>
    <Problems rows={[
      ["That key is already trusted", "Nothing more to do."],
      ["Give the full 64-character fingerprint", "Copy the whole fingerprint, not the word FINGERPRINT."],
      ["Someone leaves or loses their phone", <><p>Enter their fingerprint in step 3, then run this:</p><Command ready={okFp}>{trust(`remove --fingerprint ${shown}`)}</Command></>]]} />
  </Top>;
}
