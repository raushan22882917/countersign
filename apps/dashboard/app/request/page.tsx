"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";
import { catalog } from "@countersign/web/catalog";
import { Loading, State, Text, api, useAction, useApi, when, type Req } from "../lib";
import { useAccount } from "../shell";

export default function Page() { return <Suspense fallback={<Loading />}><Detail /></Suspense>; }

function Countdown({ to, now }: { to: string; now: string }) {
  const [left, setLeft] = useState(0);
  useEffect(() => {
    const skew = Date.parse(now) - Date.now();
    const f = () => setLeft(Math.max(0, Math.floor((Date.parse(to) - Date.now() - skew) / 1000)));
    f(); const t = setInterval(f, 1000); return () => clearInterval(t);
  }, [to, now]);
  return <span className="num">{Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")} left</span>;
}

function Detail() {
  const id = useSearchParams().get("id") ?? "";
  const { account } = useAccount();
  const { data: r, error, load } = useApi<Req>(id ? `/v1/requests/${encodeURIComponent(id)}` : null, 2000);
  const { busy, run, note } = useAction();
  if (!r) return error?.status === 404 || !id ? <p>This request does not exist, or you cannot see it. <Link href="/">Back to requests</Link></p> : <Loading error={error} />;
  const op = catalog[r.type];
  const target = r.envelope ? Object.entries(JSON.parse(r.envelope).target as Record<string, string>) : [];
  const waiting = r.state === "pending";
  const mine = r.person_id === account.me.id;
  return <>
    <p><Link href="/">Requests</Link></p>
    <div className="head"><h1>{op?.title ?? r.type}</h1>
      <div className="row">
        {waiting && !mine && account.approval_keys.length > 0 && <a className="button main" href={`${account.approver_url}/#${r.id}`} target="_blank" rel="noreferrer">Review and decide</a>}
        {mine && ["preparing", "pending", "approved"].includes(r.state) && <button disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/requests/${r.id}/cancel`, {}); await load(); })}>Cancel request</button>}
      </div></div>
    {note}
    <section className="block"><h2>Status</h2><dl>
      <dt>Now</dt><dd><State r={r} />{waiting && r.decide_by && r.now && <> · <Countdown to={r.decide_by} now={r.now} /></>}</dd>
      {r.detail && <><dt>Detail</dt><dd><Text>{r.detail}</Text></dd></>}
      <dt>Approvals</dt><dd>{r.approvals} of {r.rule.approvals}, from {r.rule.groups.join(" or ")}</dd>
      {r.decisions?.map((d) => <div key={d.name + d.verdict} style={{ display: "contents" }}><dt><Text>{d.name}</Text></dt><dd>{({ approve: "Approved", deny: "Denied", report: "Denied and reported" } as Record<string, string>)[d.verdict]} · {when(d.created_at)}</dd></div>)}
    </dl></section>
    <section className="block"><h2>Exact operation</h2><dl>
      <dt>Account</dt><dd>{r.account}</dd>
      {(op?.parameters ?? []).map((p) => <div key={p.name} style={{ display: "contents" }}><dt>{p.label}</dt><dd>{r.parameters[p.name]}</dd></div>)}
      <dt>Effect</dt><dd>{op?.effect} {op?.reversible ? "This can be undone." : "This cannot be undone."}</dd>
      {target.map(([k, v]) => <div key={k} style={{ display: "contents" }}><dt>{k}</dt><dd><Text>{v}</Text></dd></div>)}
    </dl></section>
    <section className="block"><h2>Request</h2><dl>
      <dt>Asked by</dt><dd><Text>{r.requester}</Text>{r.requester_kind === "agent" && <>, an agent owned by <Text>{r.person}</Text></>}</dd>
      <dt>Asked</dt><dd className="num">{when(r.created_at)}</dd>
      <dt>Reason (not verified)</dt><dd><Text>{r.justification}</Text></dd>
      {r.digest && <><dt>Signed fingerprint</dt><dd><code>{r.digest}</code></dd></>}
    </dl></section>
  </>;
}
