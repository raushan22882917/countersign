"use client";
import Link from "next/link";
import { useState } from "react";
import { Ago, Dialog, Loading, Secret, Text, api, useAction, useApi, when } from "../lib";
import { SystemLogo, accountOf } from "../system";

interface Data {
  systems: { account: string; since: string; computer_id: string; computer: string; online: boolean }[];
  tokens: { id: string; name: string; owner: string; created_at: string; used_at: string | null }[];
  passkeys: { fingerprint: string; site: string; created_at: string; id: string; name: string }[];
  links: { id: string; name: string; kind: string; expires_at: string }[];
}
type Token = Data["tokens"][number];
const old = (at: string) => Date.now() - Date.parse(at) > 90 * 864e5;
const kinds: Record<string, string> = { dashboard: "Invitation to sign in", approver: "Link to set up approvals", computer: "Code for a computer", agents: "Code to set up agents" };

export default function Keys() {
  const { data, error, load } = useApi<Data>("/v1/keys", 15_000), { busy, run, note } = useAction();
  const [ask, setAsk] = useState<Token>(), [secret, setSecret] = useState<{ name: string; value: string }>();
  const head = <><div className="head"><h1>Keys</h1></div><p>Your real keys stay on your own computer. This page only shows which ones exist.</p></>;
  if (!data) return <>{head}<Loading error={error} /></>;
  return <>{head}{note}
    {secret && <Secret title={`New key for ${secret.name}`} value={secret.value}>Copy it now. It is not shown again. The old one no longer works, so set the agent up again with this one, under Connect.</Secret>}
    <h2>Your apps</h2>
    {!data.systems.length ? <div className="block"><h2>No app is connected</h2><p>Connect one and it appears here.</p><Link className="button" href="/connect/">Connect an app</Link></div> :
      <div className="scroll"><table className="stack"><thead><tr><th>App</th><th>Key is kept on</th><th>Status</th><th>Since</th></tr></thead><tbody>{data.systems.map((k) => { const id = k.account.split(":")[0]!; return <tr key={k.account + k.computer_id}>
        <td className="full"><Link className="named strong" href={`/system/?id=${id}`}><SystemLogo id={id} size={20} />{accountOf(k.account)}</Link></td><td>{k.computer}</td><td className={k.online ? "green" : "amber"}>{k.online ? "On" : "Off"}</td><td className="num" data-l="Since">{when(k.since)}</td></tr>; })}</tbody></table></div>}
    <details className="fold"><summary>How to replace a key</summary><p>Make a new key in the app, connect the app again on that computer, then delete the old key in the app.</p></details>
    <h2>AI agents</h2><p>An agent’s key only lets it ask. It cannot approve anything. Change them all at once under <Link href="/guard/">Agent safety</Link>.</p>
    {!data.tokens.length ? <p className="quiet">No agents yet.</p> : <div className="scroll"><table className="stack"><thead><tr><th>Agent</th><th>Owner</th><th>Created</th><th>Last used</th><th><span className="hidden">Action</span></th></tr></thead><tbody>{data.tokens.map((t) => <tr key={t.id}>
      <td className="full"><Link className="strong" href={`/person/?id=${t.id}`}><Text>{t.name}</Text></Link></td><td data-l="Owner"><Text>{t.owner}</Text></td><td className={old(t.created_at) ? "amber" : ""} data-l="Created"><Ago at={t.created_at} />{old(t.created_at) && ", replace it"}</td><td data-l="Used">{t.used_at ? <Ago at={t.used_at} /> : <span className="quiet">Not yet</span>}</td>
      <td className="act"><button className="link" disabled={busy} onClick={() => setAsk(t)}>Replace</button></td></tr>)}</tbody></table></div>}
    {data.links.length > 0 && <><h2>Unused invitations and codes</h2><div className="scroll"><table className="stack"><thead><tr><th>For</th><th>What it is</th><th>Ends</th><th><span className="hidden">Action</span></th></tr></thead><tbody>{data.links.map((l) => <tr key={l.id}>
      <td className="full"><strong><Text>{l.name}</Text></strong></td><td>{kinds[l.kind]}</td><td className="num" data-l="Ends">{when(l.expires_at)}</td><td className="act"><button className="link" disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/links/${l.id}/cancel`, {}); await load(); })}>Cancel</button></td></tr>)}</tbody></table></div></>}
    <h2>Fingerprint and face sign-ins</h2><p>Each person can turn off their own under <Link href="/devices/">Signed-in devices</Link>.</p>
    <div className="scroll"><table className="stack"><thead><tr><th>Person</th><th>Used for</th><th>Created</th><th>ID</th></tr></thead><tbody>{data.passkeys.map((k) => <tr key={k.fingerprint + k.site}>
      <td className="full"><Link className="strong" href={`/person/?id=${k.id}`}><Text>{k.name}</Text></Link></td><td>{k.site === "approver" ? "Approvals" : "Signing in"}</td><td><Ago at={k.created_at} /></td><td className="mono" title={k.fingerprint}>{k.fingerprint.slice(0, 16)}…</td></tr>)}</tbody></table></div>
    {ask && <Dialog title={`Replace the key for ${ask.name}?`} onClose={() => setAsk(undefined)}><p>The old key stops working right away. The agent cannot ask for anything until you give it the new one. Do this if the key may have leaked.</p>
      <div className="row"><button className="danger" disabled={busy} onClick={() => { const t = ask; setAsk(undefined); run(async () => { const o = await api<{ token: string }>("POST", `/v1/agents/${t.id}/token`, {}); setSecret({ name: t.name, value: o.token }); await load(); }); }}>Replace key</button><button onClick={() => setAsk(undefined)}>Cancel</button></div></Dialog>}
  </>;
}
