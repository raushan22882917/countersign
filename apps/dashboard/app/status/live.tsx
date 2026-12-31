"use client";
import { useEffect, useState } from "react";
import { Icon } from "../icons";

interface Now { database: boolean; executor: boolean; approvals: boolean; checked_at: string }
const parts = [["website", "Website", "Requests, policy and evidence"], ["database", "Database", "Where requests and evidence are stored"], ["approvals", "Approval page", "Where people approve on their phones"], ["executor", "Practice system", "Checks signatures and runs practice operations"]] as const;

export function Live() {
  const [now, setNow] = useState<Now>(), [down, setDown] = useState(false);
  useEffect(() => {
    const read = () => { if (!document.hidden) fetch("/v1/status").then(async (r) => { if (!r.ok) throw new Error(); setNow(await r.json()); setDown(false); }).catch(() => setDown(true)); };
    read(); const t = setInterval(read, 15_000); document.addEventListener("visibilitychange", read);
    return () => { clearInterval(t); document.removeEventListener("visibilitychange", read); };
  }, []);
  const state = (k: typeof parts[number][0]) => down ? (k === "website" ? false : undefined) : !now ? undefined : k === "website" ? true : now[k];
  return <><ul className="parts" aria-live="polite">{parts.map(([k, name, text]) => { const ok = state(k); return <li key={k}><div><strong>{name}</strong><span>{text}</span></div>
    <span className={`status ${ok === undefined ? "quiet" : ok ? "green" : "red"}`}>{ok !== undefined && <Icon name={ok ? "done" : "warn"} size={18} />}{ok === undefined ? (down ? "Not known" : "Checking") : ok ? "Working" : "Not working"}</span></li>; })}</ul>
    <p className="checked">{down ? "The server cannot be reached. This page keeps trying." : now ? `Checked at ${new Date(now.checked_at).toLocaleTimeString()}. Updates every 15 seconds.` : "Checking now"}</p></>;
}
