"use client";
import Link from "next/link";
import type { ReactNode } from "react";
import { Loading, when } from "../lib";
import { useAccount } from "../shell";
import { agents, others } from "./items";
import { providers } from "./providers";
import { accountsOf, Logo, useStatus } from "./parts";

function Card({ id, name, logos, text, status }: { id: string; name: string; logos: string[]; text: string; status: ReactNode }) {
  return <Link className="card" href={`/connect/${id}/`}><Logo names={logos} /><strong>{name}</strong><span className="quiet">{text}</span><span className="state">{status}</span></Link>;
}
const on = (s: string) => <span className="green">{s}</span>, off = (s: string) => <span className="quiet">{s}</span>;

export default function Connect() {
  const { account } = useAccount();
  const { data, error } = useStatus();
  if (!data) return <><div className="head"><h1>Connect</h1></div><Loading error={error} /></>;
  const get = (id: string) => others.find((o) => o.id === id)!;
  const trusted = Math.max(0, ...data.executors.map((e) => e.trusted_keys));
  const real = ["github", "aws", ...providers.map((p) => p.id)].flatMap((p) => accountsOf(data, p));
  const phone = account.approval_keys.length > 0;
  const steps: [boolean, string, string, string][] = [
    [phone, "phone", "Set up your phone", "You approve requests there."],
    [trusted > 0, "approvers", "Accept your approval key", "The executor ignores your approvals until you do."],
    [data.agents.length > 0, "claude", "Connect a coding agent", "It can then ask for operations, and is stopped from running common ones itself."],
    [real.length > 0, "github", "Connect a real system", "Start with a test repository."],
    [data.approvers > 1, "approvers", "Add a second approver", "Operations that cannot be undone need two people."],
  ];
  const system = (id: string) => { const a = accountsOf(data, id); return a.length ? on(a.length === 1 ? "Connected" : `${a.length} connected`) : off("Not connected"); };
  return <>
    <div className="head"><h1>Connect</h1></div>
    <section className="block"><h2>Setup order</h2><ol className="todo">
      {steps.map(([done, id, title, why]) => <li key={title}><Link href={`/connect/${id}/`}>{title}</Link><span className="quiet">{why}</span><span>{done ? on("Done") : <span className="amber">To do</span>}</span></li>)}</ol></section>
    <h2>Coding agents</h2>
    <p>Each guide connects one agent. To connect every agent on a computer at once, use <Link href="/agents/">one command for all</Link>.</p>
    <div className="cards">{agents.map((a) => {
      const seen = data.agents.find((x) => x.client === a.id);
      return <Card key={a.id} {...a} text={a.tested ? "Tested with the real program" : "Built from its documentation"} status={seen ? on(`Connected, last heard ${when(seen.last_seen_at)}`) : off("Not heard from yet")} />;
    })}</div>
    <h2>Systems to protect</h2>
    <p>The executor on your server holds the key and runs an approved operation once. <Link href="/systems/">See every operation it can run</Link>.</p>
    <div className="cards"><Card {...get("github")} status={system("github")} /><Card {...get("aws")} status={system("aws")} />
      {providers.map((p) => <Card key={p.id} id={p.id} name={p.name} logos={p.logos} text={p.text} status={system(p.id)} />)}</div>
    <h2>Approvals and alerts</h2>
    <div className="cards"><Card {...get("phone")} status={phone ? on("Set up") : off("Not set up")} />
      <Card {...get("slack")} status={data.slack ? on("Connected") : off("Not connected")} />
      <Card {...get("approvers")} status={data.approvers > 1 ? on(`${data.approvers} people can approve`) : <span className="amber">{data.approvers === 1 ? "Only one person" : "Nobody yet"}</span>} /></div>
    <p className="quiet">Figma cannot be connected. Its REST API cannot delete files, so there is nothing for an approval to run. Use the roles in Figma to limit who can delete.</p>
    <p className="quiet">Other systems not listed here cannot be connected yet. Logos belong to their owners and only show what each guide is for.</p>
  </>;
}
