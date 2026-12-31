"use client";
import Link from "next/link";
import { useState, type ReactNode } from "react";
import { Activity, type Day } from "./activity";
import { accountsOf, ownOf, useStatus, type Status } from "./connect/parts";
import { Icon, type IconName } from "./icons";
import { Ago, Loading, Tabs, useApi, type Req } from "./lib";
import { needs, RequestTable, Waiting } from "./list";
import { Setup } from "./setup";
import { useAccount } from "./shell";
import { SystemLogo } from "./system";
import { providers } from "@countersign/web/catalog";

interface Overview { days: Day[]; states: Record<string, number>; median_seconds: number | null; admin?: { agents: number; locked: number; sessions: number; evidence: number; incidents: number } }
const took = (s: number) => s < 60 ? `${Math.round(s)} sec` : s < 3600 ? `${Math.round(s / 60)} min` : `${(s / 3600).toFixed(1)} h`;

/** One line across: who asks, who approves, what holds the keys, what is protected. A gap shows where it is still open. */
function Chain({ s, agent }: { s: Status; agent?: string }) {
  const own = ownOf(s), online = own.filter((e) => e.online).length;
  const accounts = Object.keys(providers).filter((p) => p !== "sandbox").flatMap((p) => accountsOf(s, p));
  const logos = [...new Set(accounts.map((a) => a.split(":")[0]!))];
  const links: [IconName, string, string, ReactNode, string, boolean][] = [
    ["requests", "Who can ask", s.agents.length === 0 ? "People only" : s.agents.length === 1 ? "1 AI agent" : `${s.agents.length} AI agents`, agent ? <>Last active <Ago at={agent} /></> : "No AI agent connected yet", "/connect/?show=agents", s.agents.length > 0],
    ["people", "Who approves", s.approvers === 1 ? "1 person" : `${s.approvers} people`, s.approvers > 1 ? "Permanent changes need two" : s.approvers ? "Add one more for permanent changes" : "Choose who can say yes", "/connect/approvers/", s.approvers > 1],
    ["computer", "Where it runs", own.length === 0 ? "No computer yet" : own.length === 1 ? own[0]!.name : `${online} of ${own.length} computers online`, own.length === 0 ? "Set up a computer of yours" : online ? "On and ready" : "Off, so nothing can run", "/connect/computer/", online > 0],
    ["policy", "What is protected", accounts.length === 0 ? "Practice only" : accounts.length === 1 ? "1 account" : `${accounts.length} accounts`, logos.length ? <span className="logos">{logos.slice(0, 6).map((l) => <SystemLogo key={l} id={l} size={18} />)}</span> : "Connect your first app", "/connect/", accounts.length > 0],
  ];
  return <ol className="chain">{links.map(([icon, role, title, text, href, ok]) => <li key={role} data-ok={ok}><span className="link-dot"><Icon name={icon} size={20} /></span>
    <span className="quiet">{role}<span className="hidden">{ok ? ", ready" : ", needs attention"}</span></span><Link href={href}>{title}</Link><span className={ok ? "quiet" : "amber"}>{text}</span></li>)}</ol>;
}

export default function Page() {
  const { account, open, mine } = useAccount();
  const [offset] = useState(() => -new Date().getTimezoneOffset());
  const [span, setSpan] = useState<"7" | "14" | "30">("14");
  const { data, error } = useApi<Overview>(`/v1/overview?offset=${offset}&days=${span}`, 10_000);
  const { data: recent } = useApi<{ requests: Req[] }>("/v1/requests?limit=6", 5000);
  const { data: s } = useStatus();
  if (!data || !s || !recent) return <><div className="head"><h1>Home</h1></div><Loading error={error} /></>;
  const n = (...k: string[]) => k.reduce((t, x) => t + (data.states[x] ?? 0), 0);
  const others = (open?.requests.length ?? 0) - mine.length;
  return <>
    <section className="now" data-calm={!mine.length}><div className="now-say"><h1>{mine.length ? needs(mine.length) : others ? (others === 1 ? "1 request waits for someone else" : `${others} requests wait for other people`) : "Nothing is waiting for you"}</h1>
      <p>{mine.length ? "Check what will happen, then approve or deny on your phone." : "Risky changes stay locked until someone you trust says yes."}</p>
      <Waiting bare />
      <div className="row"><Link className="button navy" href="/new/">New request</Link>{others > 0 && <Link className="button clear" href="/requests/?state=open">See what is waiting</Link>}</div></div>
      <img src="/lock-closed.webp" alt="" width={420} height={420} /></section>
    <Setup data={s} />
    {data.admin && data.admin.locked > 0 && <p className="banner"><Icon name="warn" />{data.admin.locked === 1 ? "1 account is locked." : `${data.admin.locked} accounts are locked.`} Two administrators must agree to unlock it. <Link href="/people/">See who</Link></p>}
    {data.admin && data.admin.incidents > 0 && <p className="banner"><Icon name="warn" />{data.admin.incidents === 1 ? "1 alert needs a look." : `${data.admin.incidents} alerts need a look.`} <Link href="/incidents/">Open {data.admin.incidents === 1 ? "it" : "them"}</Link></p>}
    <Chain s={s} agent={s.agents.map((a) => a.last_seen_at).sort().at(-1)} />
    <div className="tools"><h2>Activity</h2><Tabs label="Period" value={span} set={setSpan} options={[["7", "7 days"], ["14", "14 days"], ["30", "30 days"]]} /></div>
    <div className="pairs">
      <section className="block"><h2>Requests, last {span} days</h2><Activity days={data.days} span={Number(span)} /></section>
      <dl className="stats">
        <div><dt>Done</dt><dd>{n("succeeded")}</dd></div>
        <div><dt>Not done</dt><dd>{n("failed", "unknown", "denied", "expired", "cancelled")}</dd></div>
        <div><dt>Usual time to answer</dt><dd>{data.median_seconds === null ? "None yet" : took(data.median_seconds)}</dd></div>
      </dl>
    </div>
    <div className="head sub"><h2>Latest requests</h2><Link href="/requests/">See all</Link></div>
    {recent.requests.length ? <RequestTable rows={recent.requests} /> : <div className="block"><h2>No requests yet</h2><p>When a person or AI agent asks to do something risky, it appears here.</p>{account.me.is_admin && <Link className="button" href="/connect/?show=agents">Connect an agent</Link>}</div>}
  </>;
}
