"use client";
import Link from "next/link";
import { useEffect, useRef } from "react";
import { Icon, type IconName } from "./icons";
import { Ago, Text, api, useApi } from "./lib";
import { titleOf } from "./system";

interface Notice { kind: "decide" | "ended" | "incident" | "stop" | "renewal"; id: string; at: string; title: string; state: string; parameters: Record<string, string> | null; unread: boolean }
interface Result { notices: Notice[]; now: string }
const ends: Record<string, [string, IconName, string]> = { succeeded: ["Done", "done", "green"], failed: ["Did not run", "stop", "red"], unknown: ["Not sure it worked", "warn", "red"], denied: ["Denied", "stop", "red"], expired: ["Nobody answered in time", "stop", ""] };

function line(n: Notice): [string, string, string, IconName, string] {
  const what = `${titleOf(n.title)}: ${Object.values(n.parameters ?? {}).join(" · ")}`;
  if (n.kind === "decide") return [`/request/?id=${n.id}`, "Needs your answer", what, "wait", "amber"];
  if (n.kind === "ended") { const [w, i, tone] = ends[n.state] ?? [n.state, "done", ""]; return [`/request/?id=${n.id}`, w, what, i, tone]; }
  if (n.kind === "incident") return [`/incident/?id=${n.id}`, "Alert", n.title, "warn", "red"];
  if (n.kind === "renewal") return ["/subscriptions/", "Renews soon", `${n.title}, on ${new Date(`${n.state}T00:00:00`).toLocaleDateString(undefined, { day: "numeric", month: "long" })}`, "wait", "amber"];
  return ["/", n.state === "on" ? "Emergency stop started" : "Emergency stop ended", n.title, n.state === "on" ? "stop" : "done", n.state === "on" ? "red" : "green"];
}

export function useNotices() {
  const o = useApi<Result>("/v1/notices", 10_000);
  return { ...o, unread: o.data?.notices.filter((n) => n.unread).length ?? 0 };
}

/** Everything this person should know about, from the last 30 days. */
export function Notices({ data, load, close }: { data?: Result; load: () => Promise<void>; close: () => void }) {
  const ref = useRef<HTMLDialogElement>(null), first = useRef(data);
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); return () => d.close(); }, []);
  // Marked as read when closed, up to what was on the screen.
  useEffect(() => () => { if (first.current?.notices.some((n) => n.unread)) api("POST", "/v1/notices/seen", { at: first.current.now }).then(load, () => {}); }, [load]);
  const list = first.current?.notices ?? [];
  return <dialog ref={ref} className="notices" aria-labelledby="notices-title" onCancel={(e) => { e.preventDefault(); close(); }} onClick={(e) => { if (e.target === ref.current) close(); }}>
    <div className="inside"><div className="head"><h2 id="notices-title">Notifications</h2><button className="plain" onClick={close}><Icon name="close" /><span className="hidden">Close notifications</span></button></div>
      {!list.length ? <p className="quiet">Nothing new in the last 30 days.</p> : <ul>{list.map((n) => { const [href, head, text, icon, tone] = line(n); return <li key={n.kind + n.id + n.state} data-unread={n.unread}><Link href={href} onClick={close}><span className={tone}><Icon name={icon} /></span>
        <span><strong>{head}{n.unread && <span className="hidden">, new</span>}</strong><span className="quiet"><Text>{text}</Text></span></span><span className="quiet"><Ago at={n.at} /></span></Link></li>; })}</ul>}</div></dialog>;
}
