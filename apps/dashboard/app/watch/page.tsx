"use client";
import Link from "next/link";
import type { ReactNode } from "react";
import { summary, words, type Entry } from "../events";
import { offOn, older, type Watch } from "../health/checks";
import { Icon, type IconName } from "../icons";
import { Loading, Text, useApi, when } from "../lib";
import { IncidentTable, StopButton, type Incident } from "../safety";
import { useAccount } from "../shell";

interface Data extends Watch { incidents: Incident[]; held: { id: string; name: string; kind: string; reason: string; since: string | null; until: string | null }[]; events: Entry[]; names: Record<string, string>;
  counts: { waiting: number; running: number; refused: number; denied: number; signed_in: number; admins: number; approvers: number } }
type Item = [tone: "red" | "amber", icon: IconName, title: string, text: ReactNode, href: string];

/** What someone should look at, worst first. An empty list is only as good as what Worlo can see. */
function attention(d: Data, stopped: boolean, admin: boolean): Item[] {
  const out: Item[] = [], high = d.incidents.filter((i) => i.severity === "high").length;
  if (stopped) out.push(["red", "stop", "Everything is stopped", "Nothing can be requested or run until an administrator ends it.", "/watch/"]);
  if (high) out.push(["red", "warn", high === 1 ? "1 serious alert is open" : `${high} serious alerts are open`, "Find out what happened, then write down what you did.", "/incidents/"]);
  for (const c of d.computers) {
    const off = offOn(c);
    if (off.length) out.push(["red", "warn", `${c.name} could be safer`, `${off.map(([, n]) => n).join(", ")} ${off.length === 1 && off[0]![0] !== "updates" ? "is" : "are"} off.`, "/health/"]);
    if (!c.online) out.push(["amber", "computer", `${c.name} is off`, c.connections ? "Approved actions for its apps cannot run until it is back on." : "Nothing is connected on it.", "/connect/computer/"]);
    if (c.version && older(c.version, d.latest)) out.push(["amber", "computer", `${c.name} needs an update`, `It runs version ${c.version}. Version ${d.latest} is ready.`, "/health/"]);
  }
  if (admin && d.counts.approvers < 2) out.push(["amber", "people", d.counts.approvers ? "Only one person can approve" : "Nobody can approve yet", "Permanent changes need two people, and nobody can approve their own request.", "/connect/approvers/"]);
  if (admin && d.counts.admins < 2) out.push(["amber", "people", "There is only one administrator", "If they lose their device, nobody can manage Worlo. Add a second one.", "/people/"]);
  return out;
}

export default function Security() {
  const { data: d, error } = useApi<Data>("/v1/watch", 5000), { account, stop } = useAccount(), admin = account.me.is_admin;
  const head = <div className="head"><h1>Safety check</h1><StopButton /></div>;
  if (!d) return <>{head}<Loading error={error} /></>;
  const items = attention(d, !!stop, admin), stats: [string, number][] = [["Waiting for a yes", d.counts.waiting], ["Running now", d.counts.running], ["Blocked or denied this week", d.counts.refused + d.counts.denied]];
  return <>{head}
    <dl className="stats flat">{stats.map(([t, n]) => <div key={t}><dt>{t}</dt><dd>{n}</dd></div>)}</dl>
    <section className="block"><h2>{items.length ? "Things to fix" : "All good"}</h2>
      {items.length ? <ul className="checks">{items.map(([tone, icon, title, text, href]) => <li key={title}><span className={tone}><Icon name={icon} /></span><span>{admin || href === "/health/" || href === "/incidents/" ? <Link href={href}>{title}</Link> : <strong>{title}</strong>}<span className="quiet">{text}</span></span></li>)}</ul> : <p>Nothing needs your attention. Worlo only sees what goes through it, so check your apps’ own security pages too.</p>}</section>
    <div className="head sub"><h2>Open alerts</h2><Link href="/incidents/">See all</Link></div>
    {d.incidents.length ? <IncidentTable rows={d.incidents} /> : <p className="quiet">None.</p>}
    {d.held.length > 0 && <><h2>Stopped people and agents</h2><div className="scroll"><table className="stack"><thead><tr><th>Who</th><th>Status</th><th>Reason</th></tr></thead><tbody>{d.held.map((p) => <tr key={p.id + (p.until ?? "")}><td className="full">{admin ? <Link className="strong" href={`/person/?id=${p.id}`}><Text>{p.name}</Text></Link> : <strong><Text>{p.name}</Text></strong>}</td>
      <td className={p.until ? "amber" : "red"}>{p.until ? `Paused until ${when(p.until)}` : `${p.reason === "Frozen" ? "Frozen" : "Locked"} since ${when(p.since!)}`}</td><td>{p.reason === "Frozen" ? admin ? <Link href="/guard/">See Agent safety</Link> : "By an administrator, or because its key may be copied" : <Text>{p.reason}</Text>}</td></tr>)}</tbody></table></div></>}
    <div className="head sub"><h2>Recent safety activity</h2>{admin && <Link href="/evidence/">Full history</Link>}</div>
    {!d.events.length ? <p className="quiet">None yet.</p> : <div className="scroll"><table className="stack"><thead><tr><th>Time</th><th>What happened</th><th>Details</th></tr></thead><tbody>{d.events.slice(0, 5).map((e) => <tr key={e.seq}><td className="num">{when(e.at)}</td><td className="nowrap"><strong>{words[e.type] ?? e.type}</strong></td><td className="full"><Text>{summary(e, d.names).replace("Sandbox executor", "Practice computer")}</Text></td></tr>)}</tbody></table></div>}
  </>;
}
