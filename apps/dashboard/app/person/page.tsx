"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { agents as known } from "../connect/items";
import { Activity } from "../guard/activity";
import { limitWords, type Limits } from "../guard/limits";
import { Ago, Dialog, Loading, Text, api, useAction, useApi, when, type Req } from "../lib";
import { RequestTable } from "../list";
import { AskAccess, access, type Principal } from "../people/access";
import { IncidentTable, type Incident } from "../safety";
import { useAccount } from "../shell";

interface Detail extends Principal { limits: Limits | null; agents: { id: string; name: string; disabled: boolean }[]; clients: { client: string; last_seen_at: string }[]; incidents: Incident[]; counts: { state: string; n: number }[] }
export default function Page() { return <Suspense fallback={<Loading />}><Person /></Suspense>; }

function Groups({ p, close, done }: { p: Principal; close: () => void; done: () => Promise<void> }) {
  const { busy, run, note } = useAction();
  return <Dialog title={`Groups for ${p.name}`} onClose={close}><form onSubmit={(e) => { e.preventDefault(); const g = String(new FormData(e.currentTarget).get("groups")).split(",").map((s) => s.trim()).filter(Boolean); run(async () => { await api("POST", `/v1/principals/${p.id}/groups`, { groups: g }); await done(); close(); }); }}>
    <label>Groups<input name="groups" autoFocus autoComplete="off" defaultValue={p.groups.join(", ")} /><span className="hint">People in “approvers” can say yes or no to requests. People in “security” can see the safety pages. Separate with commas.</span></label>
    <p>After adding an approver, <Link href="/connect/approvers/">finish setting them up</Link> on your computer. After removing one, remove them there too.</p>
    <div className="row"><button className="main" disabled={busy}>Save</button><button type="button" onClick={close}>Cancel</button></div>{note}</form></Dialog>;
}

function Person() {
  const id = useSearchParams().get("id") ?? "", { account, reload } = useAccount();
  const { data: p, error, load } = useApi<Detail>(id ? `/v1/principals/${encodeURIComponent(id)}` : null, 10_000);
  const { data: recent } = useApi<{ requests: Req[]; more: boolean }>(id ? `/v1/requests?limit=10&who=${encodeURIComponent(id)}` : null, 10_000);
  const { busy, run, note } = useAction(), [ask, setAsk] = useState<"lock" | "off" | "groups">();
  if (!p) return error?.status === 404 || !id ? <div className="block"><h1>Not found</h1><Link className="button" href="/people/">See everyone</Link></div> : <><h1>Person or agent</h1><Loading error={error} /></>;
  const agent = p.kind === "agent", n = (...k: string[]) => p.counts.filter((c) => k.includes(c.state)).reduce((t, c) => t + c.n, 0), done = async () => { await load(); await reload(); };
  return <>
    <p className="crumb"><Link href="/people/">People and agents</Link></p>
    <div className="head"><h1><Text>{p.name}</Text></h1>{!p.disabled && <div className="row">{!agent && <button onClick={() => setAsk("groups")}>Change groups</button>}
      {p.paused_until && <button disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/principals/${p.id}/resume`, {}); await load(); })}>End the pause</button>}
      {p.id !== account.me.id && <>{!p.locked && <button onClick={() => setAsk("lock")}>Lock</button>}<button onClick={() => setAsk("off")}>Turn off</button></>}</div>}</div>{note}
    <div className="pairs"><section className="block"><h2>{agent ? "About this agent" : "About"}</h2><dl>
      <dt>Status</dt><dd>{access(p)}{p.paused_until && <> until {when(p.paused_until)}</>}</dd>
      {agent ? <><dt>Owner</dt><dd>{p.owner_id && <Link href={`/person/?id=${p.owner_id}`}><Text>{p.owner ?? ""}</Text></Link>}, who can never approve its requests</dd>
        <dt>Key</dt><dd>{p.renews ? "Its own" : "Needs a new setup"}</dd><dt>Limits</dt><dd>{limitWords(p.limits)}. <Link href="/guard/">Stop or limit it</Link></dd>
        <dt>Used by</dt><dd>{p.clients.length ? p.clients.map((c) => <span key={c.client} className="lineup">{known.find((k) => k.id === c.client)?.name ?? c.client}, <Ago at={c.last_seen_at} /></span>) : "Nothing yet"}</dd></>
        : <><dt>Email</dt><dd><Text>{p.email ?? ""}</Text></dd><dt>Role</dt><dd>{p.is_admin ? "Administrator" : "Member"}</dd><dt>Groups</dt><dd>{p.groups.join(", ") || "None"}</dd>
          <dt>Set up to approve</dt><dd>{p.approval_keys ? "Yes" : "Not yet"}</dd>
          <dt>Owns</dt><dd>{p.agents.length ? p.agents.map((a) => <span key={a.id} className="lineup"><Link href={`/person/?id=${a.id}`}><Text>{a.name}</Text></Link>{a.disabled && ", turned off"}</span>) : "No agents"}</dd></>}
      <dt>Added</dt><dd>{when(p.created_at)}</dd></dl></section>
      <dl className="stats"><div><dt>Done, 30 days</dt><dd>{n("succeeded")}</dd></div><div><dt>Not done, 30 days</dt><dd>{n("failed", "unknown", "denied", "expired", "cancelled")}</dd></div></dl></div>
    {p.incidents.length > 0 && <><h2>Alerts</h2><IncidentTable rows={p.incidents} /></>}
    <h2>{agent ? "Latest requests" : "Latest requests, with their agents"}</h2>
    {!recent ? <Loading /> : recent.requests.length ? <RequestTable rows={recent.requests} /> : <p className="quiet">None yet.</p>}
    {agent && <><details className="fold"><summary>Everything it did</summary><Activity id={p.id} /></details></>}
    {ask === "groups" ? <Groups p={p} close={() => setAsk(undefined)} done={done} /> : ask && <AskAccess what={ask} p={p} close={() => setAsk(undefined)} done={load} />}
  </>;
}
