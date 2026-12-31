"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { Icon } from "../icons";
import { Loading, Text, api, useAction, useApi, when } from "../lib";
import { useAccount } from "../shell";
import { IncidentState, Severity, type Incident } from "../safety";

export default function Page() { return <Suspense fallback={<Loading />}><Detail /></Suspense>; }

const words = { open: "Opened again", investigating: "Being looked at", resolved: "Solved" } as Record<string, string>;

function Detail() {
  const id = useSearchParams().get("id") ?? "";
  const { data: i, error, load } = useApi<Incident>(id ? `/v1/incidents/${encodeURIComponent(id)}` : null, 5000);
  const admin = useAccount().account.me.is_admin, { busy, run, note } = useAction(), [text, setText] = useState("");
  if (!i) return error?.status === 404 || !id ? <div className="block"><h1>Alert not found</h1><Link className="button" href="/incidents/">See all alerts</Link></div> : <><h1>Alert</h1><Loading error={error} /></>;
  const save = (state: string) => run(async () => { await api("POST", `/v1/incidents/${i.id}`, { state, note: text }); setText(""); await load(); });
  let was = "open";
  return <>
    <p className="crumb"><Link href="/incidents/">Alerts</Link></p>
    <div className="head"><h1><Text>{i.title}</Text></h1></div>
    <div className="pairs">
      <section className="block"><h2>What happened</h2>{i.detail && <p><Text>{i.detail}</Text></p>}<dl>
        <dt>Status</dt><dd><IncidentState s={i.state} /></dd><dt>How serious</dt><dd><Severity level={i.severity} /></dd>
        <dt>When</dt><dd>{when(i.opened_at)}, {i.opened_by ? <>by <Text>{i.opened_by}</Text></> : "by Worlo"}</dd>
        {i.principal_id && <><dt>{i.principal_kind === "agent" ? "Agent" : "Person"}</dt><dd>{admin ? <Link href={`/person/?id=${i.principal_id}`}><Text>{i.principal ?? ""}</Text></Link> : <Text>{i.principal ?? ""}</Text>}</dd></>}
        {i.request_id && admin && <><dt>Request</dt><dd><Link href={`/request/?id=${i.request_id}`}>Open the request</Link></dd></>}
        <dt>Alert number</dt><dd><code>{i.id}</code></dd></dl></section>
      <section className="block"><h2>What was done</h2><ol className="timeline"><li><span className="dot"><Icon name="warn" size={14} /></span><span>Alert opened</span><span className="quiet num">{when(i.opened_at)}</span></li>
        {i.notes?.map((n) => { const moved = n.state !== was; was = n.state; return <li key={n.id}><span className={`dot ${n.state === "resolved" ? "green" : ""}`}><Icon name={n.state === "resolved" ? "done" : "wait"} size={14} /></span><span>{moved ? `${words[n.state]}, ` : ""}<Text>{n.person}</Text>{n.note && <><br /><Text>{n.note}</Text></>}</span><span className="quiet num">{when(n.created_at)}</span></li>; })}</ol></section>
    </div>
    <section className="block"><h2>{i.state === "resolved" ? "Open it again" : "Add to it"}</h2><label className="field long">What you found or did<textarea rows={3} maxLength={2000} value={text} onChange={(e) => setText(e.target.value)} /><span className="hint">{i.state !== "resolved" && "Write this before you mark it as solved. "}It stays in the history, so leave out passwords and keys.</span></label>
      <div className="row">{i.state === "resolved" ? <button disabled={busy || !text.trim()} onClick={() => save("open")}>Open again</button> : <>
        <button className="main" disabled={busy || !text.trim()} onClick={() => save("resolved")}>Mark as solved</button>
        {i.state === "open" && <button disabled={busy} onClick={() => save("investigating")}>I am looking at it</button>}
        <button disabled={busy || !text.trim()} onClick={() => save(i.state)}>Add note</button></>}</div>{note}</section>
  </>;
}
