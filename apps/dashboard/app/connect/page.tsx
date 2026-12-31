"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Fragment, Suspense, useState, type ReactNode } from "react";
import { Icon } from "../icons";
import { Loading, Search, Tabs } from "../lib";
import { sets } from "../sets";
import { useAccount } from "../shell";
import { agents, others } from "./items";
import { providers } from "./providers";
import { accountsOf, Logo, ownOf, useStatus } from "./parts";

function Tile({ id, name, logos, text, state }: { id: string; name: string; logos: string[]; text: string; state?: ReactNode }) {
  return <Link className="tile" href={`/connect/${id}/`}><Logo names={logos.slice(0, 1)} size={24} /><span><strong>{name}</strong><span className="quiet clip" title={text}>{text}</span></span>{state && <span className="state">{state}</span>}</Link>;
}
const on = (s: string) => <span className="green"><Icon name="done" size={16} />{s}</span>;
type Show = "all" | "agents" | "systems" | "connected";
const shows: [Show, string][] = [["all", "All"], ["systems", "Apps"], ["agents", "AI agents"], ["connected", "Connected"]];

export default function Page() { return <Suspense fallback={<Loading />}><Connect /></Suspense>; }

function Connect() {
  const { account } = useAccount();
  const { data, error } = useStatus();
  const [find, setFind] = useState("");
  const from = useSearchParams().get("show"), [show, setShow] = useState<Show>(shows.find(([k]) => k === from)?.[0] ?? "all");
  if (!data) return <><div className="head"><h1>Connect</h1></div><Loading error={error} /></>;
  const own = ownOf(data), trusted = Math.max(0, ...own.map((e) => e.trusted_keys));
  const info = new Map([...others, ...providers].map((p) => [p.id, p]));
  const has = (name: string) => name.toLowerCase().includes(find.toLowerCase().trim());
  const live = (id: string) => accountsOf(data, id).length, seen = (id: string) => data.agents.find((x) => x.client === id);
  const groups = sets.map(([title, ids]): [string, string[]] => [title, ids.filter((id) => info.has(id) && has(info.get(id)!.name) && (show !== "connected" || live(id)))]).filter(([, ids]) => ids.length && show !== "agents");
  const shown = agents.filter((a) => has(a.name) && show !== "systems" && (show !== "connected" || seen(a.id)));
  const phone = account.approval_keys.length > 0, real = sets.some(([, ids]) => ids.some(live));
  const steps: [boolean, string, string, string][] = [
    [phone, "phone", "Set up your phone", "You say yes or no there."],
    [own.length > 0, "computer", "Set up your computer", "It keeps your keys, so Worlo never has them."],
    [trusted > 0, "approvers", "Let your computer trust your phone", "One command. Until then, your yes does not count."],
    [data.agents.length > 0, "claude", "Connect an AI agent", "It then asks you before doing something risky."],
    [real, "github", "Connect a real app", "Start with a test project."],
    [data.approvers > 1, "approvers", "Add a second approver", "Permanent changes need two people."],
  ];
  const next = steps.findIndex(([done]) => !done), left = steps.filter(([done]) => !done).length;
  return <>
    <div className="head"><h1>Connect</h1></div>
    {left > 0 && <section className="block"><h2>{steps.length - left} of {steps.length} setup steps done</h2><ol className="todo">
      {steps.map(([done, id, title, why], i) => <li key={title} data-done={done} data-next={i === next}><span className="tick">{done ? <Icon name="done" size={14} /> : i + 1}</span><span><Link href={`/connect/${id}/`}>{title}</Link><span className="quiet">{why}</span></span>
        {done ? <span className="green">Done</span> : i === next ? <Link className="button main" href={`/connect/${id}/`}>Start</Link> : <span className="quiet">To do</span>}</li>)}</ol></section>}
    <h2>The basics</h2>
    <div className="cards four">{(["computer", "phone", "approvers", "slack"] as const).map((id) => { const o = info.get(id)!, online = own.filter((e) => e.online).length;
      return <Tile key={id} {...o} state={id === "computer" ? own.length > 0 && (online ? on("On") : <span className="amber">Off</span>) : id === "phone" ? phone && on("Set up") : id === "slack" ? data.executors.some((e) => e.slack) && on("Connected") : data.approvers > 1 ? on(`${data.approvers} people`) : <span className="amber">{data.approvers === 1 ? "1 person" : "Nobody"}</span>} />; })}</div>
    <div className="tools"><Tabs label="Show" options={shows} value={show} set={setShow} /><Search label="Find an app or agent" value={find} set={setFind} /></div>
    {!groups.length && !shown.length && <div className="block"><h2>{find ? `Nothing here is called “${find}”` : "Nothing is connected yet"}</h2><p>{find ? "If it is not listed, it cannot be connected yet." : "Choose All to see what can be."}</p></div>}
    {groups.map(([title, ids]) => <Fragment key={title}><h2>{title}</h2><div className="cards">{ids.map((id) => { const c = live(id); return <Tile key={id} {...info.get(id)!} state={c > 0 && on(c === 1 ? "Connected" : `${c} connected`)} />; })}</div></Fragment>)}
    {shown.length > 0 && <><h2>AI agents</h2><p>The quickest way: <Link href="/agents/">connect every agent on a computer at once</Link>.</p>
      <div className="cards">{shown.map((a) => <Tile key={a.id} {...a} text={a.tested ? "Tested with the real program" : "Built from its documentation"} state={seen(a.id) && on("Connected")} />)}</div></>}
    <details><summary>Something is missing</summary>
      <p>Figma cannot be connected. Its REST API cannot delete files, so there is nothing for an approval to run. Use the roles in Figma to limit who can delete.</p>
      <p>Keka is not connected yet. Its way to end someone’s employment needs type numbers its documentation does not explain, and we do not guess with a person’s job.</p>
      <p>Other systems not listed here cannot be connected yet. Logos belong to their owners and only show what each guide is for.</p></details>
  </>;
}
