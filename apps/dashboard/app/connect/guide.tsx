"use client";
import Link from "next/link";
import { useState, type ReactNode } from "react";
import { Loading, when } from "../lib";
import { useAccount } from "../shell";
import { AgentCode } from "../agents/code";
import { Download } from "../agents/download";
import { agents, type AgentItem } from "./items";
import { Computer } from "./computer";
import { accountsOf, Command, Connected, Field, keysTool, Logo, NeedsComputer, ownOf, Problems, Step, Steps, Top, useHost, useStatus, type Status } from "./parts";
import { ProviderGuide, providers } from "./providers";

const yes = (s: string) => <span className="green">{s}</span>, no = (s: string) => <span className="quiet">{s}</span>;

export function Guide({ id }: { id: string }) {
  const { data, error, load } = useStatus();
  if (!data) return <Loading error={error} />;
  const agent = agents.find((a) => a.id === id);
  if (agent) return <Agent a={agent} s={data} />;
  const provider = providers.find((p) => p.id === id);
  if (provider) return <ProviderGuide p={provider} s={data} />;
  if (id === "github") return <GitHub s={data} />;
  if (id === "aws") return <Aws s={data} />;
  if (id === "computer") return <Computer s={data} load={load} />;
  if (id === "slack") return <Slack s={data} />;
  if (id === "phone") return <Phone />;
  return <Approvers s={data} />;
}

function Agent({ a, s }: { a: AgentItem; s: Status }) {
  const seen = s.agents.find((x) => x.client === a.id), [code, setCode] = useState("");
  return <Top name={a.name} logos={a.logos} status={seen ? yes(`Connected, last heard ${when(seen.last_seen_at)}`) : no("Not heard from yet")}>
    <p>After this, {a.name} asks you before doing something risky. It can never approve anything itself.</p>
    <Steps>
      <Step title="Create a code"><p>It gives {a.name} its own key, which only lets it ask.</p><AgentCode code={code} set={setCode} /></Step>
      <Step title="Run this on the computer where the agent works"><Download args={`${a.id} --code ${code || "CODE"}`} ready={!!code} />
        <p>It makes the key there, lists the files it will change, and waits for your yes. It keeps a copy of each file in <code>~/.countersign/backups</code>. For {a.name} it changes:</p>
        <ul>{a.files.map((f) => <li key={f}><code>{f}</code></li>)}</ul></Step>
      {a.extra && <Step title="One more step for this agent"><p>{a.extra}</p></Step>}
      <Step title={`Restart ${a.name}`}><p>Close it fully and open it again. It reads these settings only when it starts.</p></Step>
      <Step title="Check the connection"><Command>~/.countersign/bin/countersign check</Command><p>{a.name} should show as ready. This page then shows it as connected within 10 seconds.</p></Step>
      <Step title="Test that it is stopped"><p>Ask the agent to run this harmless command. It only prints words, but it looks like a protected one, so it must be blocked:</p>
        <Command>echo terraform destroy</Command><p>If the words are printed, the hook is not active. Repeat the steps above.</p></Step>
      <Step title="Test a request"><p>Send this to the agent, then approve it on your phone within five minutes. It only touches the practice system.</p>
        <Command>Use the countersign tools to list the actions. Then ask to delete the practice database reports-old in sandbox:demo. The reason is: testing the connection.</Command></Step>
    </Steps>
    <h2>Good to know</h2>
    <ul>
      <li>{a.tested ? "This was tested by running the real program." : "This follows the maker’s documentation. It has not been tested with the real program, so do not skip the two tests."}</li>
      <li>If the hook itself breaks, commands are {a.breaks}.</li>
      <li>The hook is a guide, not a wall: an agent can write a command in a way the hook does not recognise. A system is only protected when no key for it is on this computer.</li></ul>
    <Problems rows={[
      ["This code does not work", "Nothing was changed. A code works once, for an hour. Load this page again and create a new one."],
      ["The agent says it has no countersign tools", `Restart ${a.name} fully, then run the check command.`],
      ["You cannot approve its request", "You own this agent. Set it up again with a code that has a different owner."],
      ["You want to undo it", <Command key="c">{`~/.countersign/bin/countersign remove ${a.id}`}</Command>]]} />
  </Top>;
}

const state = (s: Status, p: string) => accountsOf(s, p).length ? yes("Connected") : no("Not connected");

function GitHub({ s }: { s: Status }) {
  const [repo, setRepo] = useState("");
  const pattern = /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$/, ok = pattern.test(repo);
  return <Top name="GitHub" logos={["github"]} status={state(s, "github")}>
    <p>Connects one repository. Giving someone admin access then needs one approver. Deleting the repository, making it public, removing someone or removing branch protection needs two.</p>
    <Connected s={s} provider="github" />
    <Steps>
      <Step title="Choose the repository"><p>Start with a test repository you do not mind changing. On GitHub’s free plan, protected branches only exist in public repositories.</p>
        <Field label="Repository" example="owner/name" pattern={pattern} bad="Write it as owner/name." value={repo} set={setRepo} /></Step>
      <Step title="Create a key on GitHub"><p>Open <a href="https://github.com/settings/personal-access-tokens/new" target="_blank" rel="noreferrer">GitHub’s new fine-grained token page</a>, signed in as someone with admin access to the repository. Fill it in like this:</p>
        <dl><dt>Token name</dt><dd>countersign</dd><dt>Resource owner</dt><dd>{ok ? repo.split("/")[0] : "The account that owns the repository"}</dd><dt>Expiration</dt><dd>30 days. A key without an end date is refused.</dd>
          <dt>Repository access</dt><dd>Only select repositories, then choose {ok ? repo.split("/")[1] : "the repository"}</dd><dt>Permissions</dt><dd>Under repository permissions, set Administration to Read and write. GitHub adds Metadata by itself. Leave the rest off.</dd></dl>
        <p>Choose <b>Generate token</b> and copy it. GitHub shows it once. An organisation may have to approve the key before it works.</p></Step>
      <Step title="Give the key to your own computer"><NeedsComputer s={s} /><p>Run this in a terminal on that computer and paste the key when asked. Nothing shows while you paste. Never put the key in a chat or on this page.</p>
        <Command ready={ok}>{`${keysTool} connect github ${ok ? repo : "OWNER/REPO"}`}</Command>
        <p>It tests the key with GitHub before saving it. If the test fails, nothing changes. The key stays on that computer.</p></Step>
      <Step title="Test it"><p>Ask a connected coding agent to use its countersign tools to add a second GitHub account you own as an admin of this repository. Then approve it on your phone. A person can ask too, under <Link href="/new/">New request</Link>, but cannot approve their own request. GitHub then sends an invitation, which you can cancel in the repository’s Collaborators settings.</p></Step>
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

const ops = [["bucket", "Delete an empty S3 bucket"], ["database", "Delete an RDS database, after a final snapshot"], ["stop", "Stop an EC2 server"], ["terminate", "Permanently delete an EC2 server"], ["port", "Open a firewall port"], ["key", "Turn off someone’s access key"], ["role", "Give an IAM role more permissions"]] as const;
function policy(on: Set<string>, account: string) {
  const st: object[] = [], add = (Sid: string, Action: string[], Resource = "*") => st.push({ Sid, Effect: "Allow", Action, Resource });
  if (on.has("bucket")) add("Buckets", ["s3:ListBucket", "s3:ListBucketVersions", "s3:GetBucketVersioning", "s3:DeleteBucket"]);
  if (on.has("database")) add("Databases", ["rds:DescribeDBInstances", "rds:DeleteDBInstance", "rds:CreateDBSnapshot", "rds:AddTagsToResource"]);
  if (on.has("stop") || on.has("terminate")) add("ReadServers", ["ec2:DescribeInstances", "ec2:DescribeInstanceAttribute"]);
  if (on.has("stop")) add("StopServers", ["ec2:StopInstances"], `arn:aws:ec2:*:${account}:instance/*`);
  if (on.has("terminate")) add("DeleteServers", ["ec2:TerminateInstances"], `arn:aws:ec2:*:${account}:instance/*`);
  if (on.has("port")) { add("ReadFirewalls", ["ec2:DescribeSecurityGroups"]); add("OpenPorts", ["ec2:AuthorizeSecurityGroupIngress"], `arn:aws:ec2:*:${account}:security-group/*`); }
  if (on.has("key")) add("AccessKeys", ["iam:ListAccessKeys", "iam:UpdateAccessKey"], `arn:aws:iam::${account}:user/*`);
  if (on.has("role")) { add("ReadRoles", ["iam:GetRole", "iam:GetPolicy"]); add("ChangeRoles", ["iam:AttachRolePolicy"], `arn:aws:iam::${account}:role/*`); }
  return JSON.stringify({ Version: "2012-10-17", Statement: st }, null, 2);
}

function Aws({ s }: { s: Status }) {
  const [id, setId] = useState("");
  const [on, setOn] = useState(new Set<string>(["bucket"]));
  const pattern = /^[0-9]{12}$/, ready = pattern.test(id);
  return <Top name="AWS" logos={["aws"]} status={state(s, "aws")}>
    <p>Connects one AWS account through a user made only for Worlo. Deleting something or opening a firewall port needs two approvers. Stopping a server, turning off a key or widening a role needs one, and attaching full administrator access is always refused.</p>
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
      <Step title="Give the key to your own computer"><NeedsComputer s={s} /><p>Run this in a terminal on that computer. It asks for the access key ID and then the secret. Nothing shows while you paste.</p>
        <Command ready={ready}>{`${keysTool} connect aws ${ready ? id : "ACCOUNT_NUMBER"}`}</Command>
        <p>It checks that the key works and belongs to this account. The key stays on that computer.</p></Step>
      <Step title="Test it"><p>Create an empty bucket, then ask to delete it under <Link href="/new/">New request</Link>. It needs two approvers who are not the person asking.</p></Step>
      <Step title="Close the other ways in"><p>Take the same permissions away from other people, roles and keys, above all those on computers where agents run. This shows which identity a computer uses:</p><Command>aws sts get-caller-identity</Command></Step>
      <Step title="Change the key regularly"><p>This key has no end date. Every 90 days, create a second one, run the command in step 6 again, then delete the old key in AWS.</p></Step>
    </Steps>
    <Problems rows={[
      ["The AWS credential belongs to a different account", "Check the account number, and which account you created the user in."],
      ["AWS refused: InvalidClientTokenId", "The access key ID is wrong or turned off. A new key can take a few seconds to work."],
      ["AWS refused: AccessDenied", "The policy does not allow this operation. Tick it in step 2 and update the policy in IAM."],
      ["The bucket is not empty", "Empty it first, including old versions. Worlo never deletes files."]]} />
  </Top>;
}

function Slack({ s }: { s: Status }) {
  return <Top name="Slack" logos={["slack"]} status={s.executors.some((e) => e.slack) ? yes("Connected") : no("Not connected")}>
    <p>Posts a message to one channel when a request needs approval. It names the action and the account and links to the approval page. Your computer sends it, for the systems connected there, so the channel’s address never reaches Worlo’s server. Nobody can approve inside Slack; that still takes a passkey.</p>
    <Steps>
      <Step title="Create a Slack app"><p>Open <a href="https://api.slack.com/apps" target="_blank" rel="noreferrer">Slack’s app page</a>, choose <b>Create New App</b>, then <b>From scratch</b>. Name it Worlo and pick your workspace. An administrator of the workspace may have to agree.</p></Step>
      <Step title="Turn on webhooks"><p>In the app’s settings, open <b>Incoming Webhooks</b> and turn on <b>Activate Incoming Webhooks</b>.</p></Step>
      <Step title="Choose the channel"><p>Choose <b>Add New Webhook to Workspace</b>, pick the channel and allow it. Everyone in that channel sees which actions are waiting. Copy the webhook address. Keep it secret: anyone who has it can post in the channel.</p></Step>
      <Step title="Give the address to your own computer"><NeedsComputer s={s} /><p>Run this in a terminal on that computer and paste the address when asked. Nothing shows while you paste.</p>
        <Command>{`${keysTool} connect slack`}</Command></Step>
      <Step title="Check it"><p>A message saying Worlo is connected appears in your channel. After that, each new request for a system on that computer posts one. Practice requests do not.</p></Step>
    </Steps>
    <Problems rows={[
      ["Slack answered 403 or 404", "The webhook was deleted or the channel archived. Add a new webhook and run the command again."],
      ["You want to disconnect it", <Command key="c">{`${keysTool} remove slack`}</Command>]]} />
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
      <Step title="Accept your key on the computer that holds the keys"><p>Until this is done, your approvals do nothing. Follow <Link href="/connect/approvers/">the approvers guide</Link>.</p></Step>
      <Step title="Test it"><p>Ask a connected agent for a practice action. Your phone should show a notification within a few seconds.</p></Step>
    </Steps>
    <Problems rows={[
      ["No notification arrives", "Open the app and check that notifications are on. Then check the phone’s own settings for Worlo, and any focus or silent mode."],
      ["The code no longer works", "It works once and for 24 hours. Show a new one."],
      ["You cannot approve a request", "You asked for it, or you own the agent that asked. Someone else must decide."],
      ["You lost the phone", "Turn off its sign-in under Signed-in devices. On each computer that holds keys, also run the remove command in the approvers guide."]]} />
  </Top>;
}

function Approvers({ s }: { s: Status }) {
  const { ssh } = useHost();
  const [fp, setFp] = useState(""), [name, setName] = useState("");
  const clean = fp.replace(/\s/g, "").toLowerCase(), okFp = /^[0-9a-f]{64}$/.test(clean), namePattern = /^[A-Za-z][A-Za-z0-9._-]{0,39}$/, okName = namePattern.test(name);
  const own = ownOf(s), shown = okFp ? clean : "FINGERPRINT", add = `add --fingerprint ${shown} --name ${okName ? name : "NAME"} --groups approvers`;
  const practice = (args: string) => `ssh -t root@${ssh} 'cd /opt/countersign && docker compose exec countersign-executor /executor trust ${args}'`;
  return <Top name="Approvers" logos={["people"]} status={<span className={s.approvers > 1 ? "green" : "amber"}>{s.approvers} {s.approvers === 1 ? "person has" : "people have"} an approval passkey</span>}>
    <p>An approval only counts when the computer that holds the keys trusts that person. You accept people there and not here, so nobody can add an approver by breaking into this dashboard.</p>
    {s.executors.length > 0 && <ul className="places">{s.executors.map((e) => <li key={e.id}><strong>{e.own ? e.name : "Practice system"}</strong><span className={e.trusted_keys ? "green" : "amber"}>{e.trusted_keys ? `Trusts ${e.trusted_keys} ${e.trusted_keys === 1 ? "person" : "people"}` : "Trusts nobody yet"}</span></li>)}</ul>}
    <Steps>
      <Step title="Invite the person"><p>Under <Link href="/people/">People and agents</Link>, choose <b>Add person</b>, keep the group <code>approvers</code>, and send the link privately. Skip this for yourself.</p></Step>
      <Step title="They set up their phone"><p>They follow <Link href="/connect/phone/">the phone guide</Link>, which gives them a fingerprint of 64 letters and numbers.</p></Step>
      <Step title="Get the fingerprint from their screen"><p>Read it from their phone in person or on a video call. Do not take it from this dashboard or a chat message: checking it at the source is what makes this safe.</p>
        <Field label="Fingerprint from their phone" example="64 letters and numbers" pattern={/^[0-9a-fA-F\s]{64,90}$/} bad="It has 64 characters, 0 to 9 and a to f." value={fp} set={setFp} />
        <Field label="First name" example="Priya" pattern={namePattern} bad="Use English letters and numbers, without spaces." value={name} set={setName} /></Step>
      <Step title="Accept the key on your own computer"><NeedsComputer s={s} /><p>Run this on {own.length > 1 ? "each computer" : "the computer"} that holds keys. Before you press Enter, compare the fingerprint with their phone once more.</p>
        <Command ready={okFp && okName}>{`${keysTool} trust ${add}`}</Command></Step>
      <Step title="Check the list"><Command>{`${keysTool} trust list`}</Command></Step>
    </Steps>
    <details className="block"><summary>The practice system has its own list</summary><p>It runs on Worlo’s server, so only the person who runs that server can change it:</p>
      <Command ready={okFp && okName}>{practice(add)}</Command><Command>{practice("list")}</Command></details>
    <h2>Why two people</h2>
    <p>Operations that cannot be undone need two approvals, and nobody can approve their own request or one from an agent they own. Unlocking a locked account also takes two administrators. With one person, all of those stay blocked.</p>
    <Problems rows={[
      ["That key is already trusted", "Nothing more to do."],
      ["Give the full 64-character fingerprint", "Copy the whole fingerprint, not the word FINGERPRINT."],
      ["Someone leaves or loses their phone", <><p>Enter their fingerprint in step 3, then run this on each computer that holds keys:</p><Command ready={okFp}>{`${keysTool} trust remove --fingerprint ${shown}`}</Command></>]]} />
  </Top>;
}
