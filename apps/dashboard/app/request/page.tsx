"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, type ReactNode } from "react";
import { catalog, riskOf } from "@countersign/web/catalog";
import { Risk } from "../safety";
import { Icon, type IconName } from "../icons";
import { Ago, Countdown, Loading, State, Text, api, openStates, useAction, useRequest, when, type Req } from "../lib";
import { useAccount } from "../shell";
import { Keys } from "../list";
import { SystemLogo, accountOf, systemOf } from "../system";

export default function Page() { return <Suspense fallback={<Loading />}><Detail /></Suspense>; }

const Pair = ({ name, children }: { name: ReactNode; children: ReactNode }) => <div className="pair"><dt>{name}</dt><dd>{children}</dd></div>;

/** Built from the evidence log, so it shows what was recorded and nothing else. */
function Timeline({ r }: { r: Req }) {
  const who = (id: string) => r.decisions?.find((d) => d.person_id === id)?.name ?? "Someone";
  const words = (t: NonNullable<Req["timeline"]>[number]): [string, IconName, string] => {
    switch (t.type) {
      case "request.created": return [`${r.requester} asked`, "done", ""];
      case "request.sealed": return ["Details checked and locked", "done", ""];
      case "request.decision": return t.verdict === "approve" ? [`${who(t.person_id)} approved`, "done", "green"] : [`${who(t.person_id)} ${t.verdict === "report" ? "denied and reported it" : "denied it"}`, "stop", "red"];
      case "permit.redeemed": return ["Approval checked again, and started", "done", ""];
      case "execution.receipt": return r.state === "succeeded" ? ["Finished", "done", "green"] : ["Did not finish", "stop", "red"];
      case "request.cancelled": return ["Cancelled", "stop", ""];
      case "request.expired": return ["Nobody answered in time", "stop", ""];
      case "request.failed": return ["Stopped before it ran", "stop", "red"];
      case "request.unknown": return ["No answer came back. Check the app itself", "warn", "red"];
    }
    return [t.type, "done", ""];
  };
  const next = ({ preparing: "Checking the details", pending: `Waiting for ${r.rule.approvals - r.approvals === 1 ? "1 approval" : `${r.rule.approvals - r.approvals} approvals`}`, approved: "Starting", executing: "Running now" } as Record<string, string>)[r.state];
  return <ol className="timeline">{r.timeline?.map((t, i) => { const [text, icon, tone] = words(t); return <li key={i}><span className={`dot ${tone}`}><Icon name={icon} size={14} /></span><span><Text>{text}</Text></span><span className="quiet num" title={new Date(t.at).toLocaleString()}>{when(t.at)}</span></li>; })}
    {next && <li className="next"><span className="dot amber"><Icon name="wait" size={14} /></span><span>{next}</span><span /></li>}</ol>;
}

function Detail() {
  const id = useSearchParams().get("id") ?? "";
  const { account } = useAccount();
  const { data: r, error } = useRequest(id);
  const { busy, run, note } = useAction();
  if (!r) return error?.status === 404 || !id ? <div className="block"><h1>Request not found</h1><p>It does not exist, or you cannot see it.</p><Link className="button" href="/requests/">See all requests</Link></div> : <Loading error={error} />;
  const op = catalog[r.type];
  const target = r.envelope ? Object.entries(JSON.parse(r.envelope).target as Record<string, string>) : [];
  const waiting = r.state === "pending", mine = r.person_id === account.me.id;
  const may = r.rule.groups.some((g) => account.me.groups.includes(g));
  const why = !waiting ? "" : mine ? "This is your own request, so someone else must decide." : r.decided_by_me ? "You said yes. One more person must agree." : !may ? "You are not an approver for this." : "";
  return <>
    <p className="crumb"><Link href="/requests/">Requests</Link></p>
    <div className="head guide"><SystemLogo id={op?.provider ?? "sandbox"} size={36} /><div><h1>{op?.title ?? r.type}</h1><span className="quiet"><Link href={`/system/?id=${op?.provider ?? "sandbox"}`}>{systemOf(r.type)}</Link>{op?.provider !== "sandbox" && <> · {accountOf(r.account).split(", ").slice(1).join(", ")}</>}</span></div></div>
    <section className="block decide" data-state={r.state} aria-live="polite"><Keys given={r.approvals} need={r.rule.approvals} size={36} /><div className="grow"><p className="big"><State r={r} />{waiting && r.decide_by && r.now && <span className="amber"><Countdown to={r.decide_by} now={r.now} /></span>}</p>
      {r.detail && <p><Text>{r.detail}</Text></p>}{why && <p className="quiet">{why}</p>}</div>
      <div className="row">
        {waiting && !mine && may && !r.decided_by_me && (account.approval_keys.length > 0 ? <a className="button main" href={`${account.approver_url}/#${r.id}`} target="_blank" rel="noreferrer">Approve or deny</a> : <Link className="button main" href="/phone/">Set up your phone</Link>)}
        {mine && ["preparing", "pending", "approved"].includes(r.state) && <button disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/requests/${r.id}/cancel`, {}); })}>Cancel request</button>}
        {!openStates.includes(r.state) && <Link className="button" href={`/new/?from=${r.id}`}>Ask again</Link>}
      </div></section>
    {note}{error && <p className="error" role="alert">{error.message} This page keeps trying.</p>}
    <div className="pairs">
      <section className="block"><h2>What will happen</h2><dl>
        {(op?.parameters ?? []).map((p) => <Pair key={p.name} name={p.label}><strong><Text>{r.parameters[p.name] ?? ""}</Text></strong></Pair>)}
        {target.map(([k, v]) => <Pair key={k} name={<Text>{k}</Text>}><Text>{v}</Text></Pair>)}
        <Pair name="Risk"><Risk type={r.type} /> {riskOf(r.type).why}</Pair>
        <Pair name="Result">{op?.effect} {op?.reversible ? "This can be undone." : <strong>This cannot be undone.</strong>}</Pair>
      </dl></section>
      <section className="block"><h2>Progress</h2><Timeline r={r} /></section>
    </div>
    <section className="block"><h2>Who asked and why</h2><dl>
      <Pair name="Asked by"><Text>{r.requester}</Text>{r.requester_kind === "agent" && <>, an AI agent of <Text>{r.person}</Text></>} · <Ago at={r.created_at} /></Pair>
      <Pair name="Their reason"><Text>{r.justification}</Text><span className="quiet"> (Worlo cannot check this)</span></Pair>
      <Pair name="Approvals">{r.approvals} of {r.rule.approvals}, from {r.rule.groups.join(" or ")}</Pair>
    </dl><details className="fold"><summary>Technical details</summary><dl><Pair name="Request number"><code>{r.id}</code></Pair><Pair name="Account"><code>{r.account}</code></Pair>{r.digest && <Pair name="Signed fingerprint"><code>{r.digest}</code></Pair>}</dl></details></section>
  </>;
}
