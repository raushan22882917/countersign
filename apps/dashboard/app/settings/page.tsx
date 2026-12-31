"use client";
import Link from "next/link";
import { useState } from "react";
import { Loading, api, useAction, useApi } from "../lib";
import { StopButton } from "../safety";
import { useAccount } from "../shell";

interface Settings { company: string; timeout_pause: number; decision_seconds: number; execution_seconds: number; policy_version: string }
const span = (s: number) => s % 60 ? `${s} seconds` : s === 60 ? "1 minute" : `${s / 60} minutes`;

export default function Page() {
  const { data, error, load } = useApi<Settings>("/v1/settings"), { reload, stop } = useAccount(), { busy, run, note } = useAction(), [saved, setSaved] = useState(false);
  if (!data) return <><div className="head"><h1>Settings</h1></div><Loading error={error} /></>;
  return <>
    <div className="head"><h1>Settings</h1></div>
    <form className="block long" onChange={() => setSaved(false)} onSubmit={(e) => { e.preventDefault(); const f = new FormData(e.currentTarget); run(async () => { await api("POST", "/v1/settings", { company: String(f.get("company")), timeout_pause: Number(f.get("pause")) }); await load(); await reload(); setSaved(true); }); }}>
      <h2>Company</h2><label>Name<input name="company" maxLength={60} defaultValue={data.company} autoComplete="organization" /><span className="hint">Shown to everyone who signs in here.</span></label>
      <label>When nobody answers in time<select name="pause" defaultValue={data.timeout_pause}><option value={0}>Just refuse the request</option><option value={15}>Also pause whoever asked, for 15 minutes</option><option value={60}>Also pause whoever asked, for 1 hour</option></select>
        <span className="hint">A pause signs the person out and stops new requests. Careful: it also happens when your approvers are just asleep.</span></label>
      <div className="row"><button className="main" disabled={busy}>Save</button>{saved && <span className="green" role="status">Saved</span>}</div>{note}</form>
    <section className="block"><h2>Locked for your safety</h2><p>These cannot be changed here, so nobody who gets into your account can weaken them.</p><dl>
      <dt>Time to decide</dt><dd>{span(data.decision_seconds)}, then the answer is no</dd><dt>Time to start after a yes</dt><dd>{span(data.execution_seconds)}</dd>
      <dt>Approval rules</dt><dd><Link href="/policy/">See who must approve what</Link></dd><dt>Whose approval counts</dt><dd><Link href="/connect/approvers/">Set on your own computer</Link></dd><dt>Your keys</dt><dd><Link href="/connect/computer/">On your own computer, never here</Link></dd></dl></section>
    <section className="block"><h2>Emergency stop</h2><p>{stop ? "It is on. End it from the notice at the top." : "Cancels everything that is waiting and refuses everything new, for the whole company."}</p><StopButton /></section>
  </>;
}
