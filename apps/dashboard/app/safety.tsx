"use client";
import Link from "next/link";
import { useState } from "react";
import { riskOf } from "@countersign/web/catalog";
import { Icon } from "./icons";
import { Dialog, Text, api, useAction, when } from "./lib";
import { useAccount } from "./shell";

export interface Stop { reason: string; by: string; at: string; lifts: number; need: number }
export interface Incident { id: string; kind: string; title: string; detail: string; severity: Level; state: "open" | "investigating" | "resolved"; principal_id: string | null; principal: string | null; principal_kind: string | null; request_id: string | null; opened_by: string | null; opened_at: string; updated_at: string; notes?: { id: number; person: string; state: string; note: string; created_at: string }[] }
export type Level = "low" | "medium" | "high";

export const Severity = ({ level, title }: { level: Level; title?: string }) => <span className={`level ${level}`} title={title}>{level[0]!.toUpperCase() + level.slice(1)}</span>;
export function Risk({ type }: { type: string }) { const r = riskOf(type); return <Severity level={r.level} title={r.why} />; }
const stateWords = { open: ["Needs a look", "red", "warn"], investigating: ["Being looked at", "amber", "wait"], resolved: ["Solved", "green", "done"] } as const;
export const IncidentState = ({ s }: { s: Incident["state"] }) => { const [w, tone, icon] = stateWords[s]; return <span className={`status ${tone}`}><Icon name={icon} size={16} />{w}</span>; };

/** Shown on every page while the emergency stop is on. */
export function StopBanner({ stop }: { stop: Stop }) {
  const { account, refresh } = useAccount(), { busy, run, note } = useAction();
  return <section className="stopped" role="status"><div><strong>Everything is stopped</strong>
    <p>Nothing can be requested or run. <Text>{stop.by}</Text> started this, {when(stop.at)}.</p><p>Reason: <Text>{stop.reason}</Text></p></div>
    {account.me.is_admin && <button disabled={busy} onClick={() => run(async () => { await api("POST", "/v1/stop/lift", {}); await refresh(); })}>{stop.need > 1 ? `Agree to end it (${stop.lifts} of ${stop.need})` : "End the stop"}</button>}{note}</section>;
}

/** Stops the whole company. It asks for a typed word, so it never happens by accident. */
export function StopButton() {
  const { account, stop, refresh } = useAccount(), { busy, run, note } = useAction();
  const [ask, setAsk] = useState(false), [reason, setReason] = useState(""), [word, setWord] = useState("");
  const close = () => { setAsk(false); setReason(""); setWord(""); };
  if (stop || !account.me.is_admin) return null;
  return <><button className="danger" onClick={() => setAsk(true)}>Emergency stop</button>
    {ask && <Dialog title="Stop everything?" onClose={close}>
      <p>Every waiting request is cancelled, and nobody can ask for or run anything through Worlo. Something that has already started cannot be called back.</p>
      <p>People can still make changes directly in your apps. Two administrators must agree to end it, or one if you are the only one.</p>
      <label className="field">Reason<input autoFocus value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} /></label>
      <label className="field">Type STOP to confirm<input value={word} autoComplete="off" onChange={(e) => setWord(e.target.value)} /></label>
      <div className="row"><button className="danger" disabled={busy || !reason.trim() || word.trim().toUpperCase() !== "STOP"} onClick={() => run(async () => { await api("POST", "/v1/stop", { reason }); await refresh(); close(); })}>Stop everything</button><button disabled={busy} onClick={close}>Cancel</button></div>{note}
    </Dialog>}</>;
}
export const IncidentRow = ({ i }: { i: Incident }) => <tr><td className="full"><Link className="strong" href={`/incident/?id=${i.id}`}><Text>{i.title}</Text></Link></td><td><Severity level={i.severity} /></td><td><IncidentState s={i.state} /></td><td className="num">{when(i.opened_at)}</td></tr>;
export const IncidentTable = ({ rows }: { rows: Incident[] }) => <div className="scroll"><table className="stack"><thead><tr><th>What happened</th><th>How serious</th><th>Status</th><th>When</th></tr></thead><tbody>{rows.map((i) => <IncidentRow key={i.id} i={i} />)}</tbody></table></div>;
