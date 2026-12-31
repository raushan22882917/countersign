"use client";
import Link from "next/link";
import { useState } from "react";
import { Command, keysTool } from "../connect/parts";
import { Ago, Dialog, Loading, Text, api, useAction, useApi, when } from "../lib";
import { SystemLogo } from "../system";
import { LimitsDialog, limitWords, type Limits } from "./limits";

interface Agent { id: string; name: string; owner: string; key_at: string; used_at: string | null; renews: boolean; renewing: boolean; frozen_at: string | null; limits: Limits | null; locked: boolean; programs: number; asked: number }
interface Bot { computer_id: string; computer: string; online: boolean; name: string; frozen_at: string | null; about: { system: string; may: string; calls: number; refused: number; last_at: string } }
interface Data { key_days: number; agents: Agent[]; bots: Bot[]; accounts: { account: string }[] }
type Ask = { what: "renew" | "freeze" } | { what: "limits"; a: Agent };
const every: [number, string][] = [[0, "Only when I ask"], [1, "Every day"], [7, "Every 7 days"], [30, "Every 30 days"], [90, "Every 90 days"]];
const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

export default function Guard() {
  const { data: d, error, load } = useApi<Data>("/v1/agents", 5000), { busy, run, note } = useAction();
  const [ask, setAsk] = useState<Ask>(), [said, setSaid] = useState("");
  const send = (path: string, body: unknown, tell: (r: { renewed: number; skipped: number; changed: number }) => string) => run(async () => { setSaid(""); const r = await api<{ renewed: number; skipped: number; changed: number }>("POST", path, body); setAsk(undefined); setSaid(tell(r)); await load(); });
  const freeze = (body: object, text: string) => send("/v1/agents/freeze", body, () => text);
  const renew = (id: string) => send("/v1/agents/renew", { id }, (r) => !r.renewed ? "Nothing to change. These agents already get a new key next time, or need a new setup first." :
    `${count(r.renewed, "old key", "old keys")} stopped working. Each agent gets a new one the next time it is used.${r.skipped ? ` ${count(r.skipped, "agent", "agents")} kept the old key and must be set up again.` : ""}`);
  if (!d) return <><div className="head"><h1>Agent safety</h1></div><Loading error={error} /></>;
  const running = d.agents.filter((a) => !a.frozen_at).length + d.bots.filter((b) => !b.frozen_at).length, fixed = d.agents.filter((a) => !a.renews), able = d.agents.length - fixed.length;
  return <>
    <div className="head"><h1>Agent safety</h1><div className="row"><button className="main" disabled={busy || !able} onClick={() => setAsk({ what: "renew" })}>Change every key</button><button className="danger" disabled={busy || !running} onClick={() => setAsk({ what: "freeze" })}>Stop all agents</button></div></div>
    <p>See your AI agents, limit what each one can ask for, and stop any of them right away.</p>
    {said && <p className="green" role="status">{said}</p>}{!ask && note}
    <h2>Agents</h2>
    {fixed.length > 0 && <div className="block"><h2>{count(fixed.length, "agent needs a new setup", "agents need a new setup")}</h2><p><Text>{fixed.map((a) => a.name).join(", ")}</Text>. Set up the computer again, and every program on it gets its own key. Then you can stop or change one without touching the others.</p><Link className="button" href="/agents/">Set up again</Link></div>}
    {!d.agents.length ? <div className="block"><h2>No AI agents yet</h2><p>One command connects every AI agent on a computer.</p><Link className="button" href="/agents/">Connect agents</Link></div> :
      <div className="scroll"><table className="stack"><thead><tr><th>Agent</th><th>Status</th><th>Last used</th><th>Limits</th><th>Actions</th></tr></thead><tbody>{d.agents.map((a) => <tr key={a.id}>
        <td className="full"><Link className="strong" href={`/person/?id=${a.id}`}><Text>{a.name}</Text></Link><br /><span className="quiet">Owned by <Text>{a.owner}</Text>{a.programs > 1 && <span className="amber">, shared by {a.programs} programs</span>}</span></td>
        <td>{a.locked ? <span className="red">Locked</span> : a.frozen_at ? <span className="red">Stopped</span> : a.renewing ? <span className="amber">Gets a new key next time</span> : "Working"}</td>
        <td data-l="Used">{a.used_at ? <Ago at={a.used_at} /> : <span className="quiet">Not yet</span>}</td><td data-l="Limits">{limitWords(a.limits)}</td>
        <td className="act"><span className="row">{a.frozen_at ? <button className="link" disabled={busy} onClick={() => freeze({ id: a.id, off: true }, `${a.name} can work again.`)}>Start again</button> : <button className="link" disabled={busy} onClick={() => freeze({ id: a.id }, `${a.name} is stopped. Its waiting requests were cancelled.`)}>Stop</button>}
          <button className="link" disabled={busy} onClick={() => setAsk({ what: "limits", a })}>Limits</button>{a.renews && !a.renewing && <button className="link" disabled={busy} onClick={() => renew(a.id)}>Change key</button>}</span></td></tr>)}</tbody></table></div>}
    <label className="field">Change keys automatically<select value={d.key_days} disabled={busy} onChange={(e) => send("/v1/agents/schedule", { days: Number(e.target.value) }, () => "Saved.")}>{every.map(([n, t]) => <option key={n} value={n}>{t}</option>)}</select><span className="hint">Each agent gets its new key by itself. You do not have to do anything.</span></label>

    <h2>Bots</h2>
    <p>Let a bot use Stripe, OpenAI and others without giving it your real key. Your computer keeps the key and checks everything the bot does.</p>
    {d.bots.length > 0 && <div className="scroll"><table className="stack"><thead><tr><th>Bot</th><th>Status</th><th>What it can do</th><th>Today</th><th>Last used</th><th>Actions</th></tr></thead><tbody>{d.bots.map((b) => <tr key={b.computer_id + b.name}>
      <td className="full"><span className="named strong"><SystemLogo id={b.about.system} size={20} />{b.name}</span><br /><span className="quiet">On <Text>{b.computer}</Text></span></td>
      <td>{b.frozen_at ? <span className="red">{b.online ? "Stopped" : "Stopped, computer is off"}</span> : b.online ? "Working" : <span className="amber">Computer is off</span>}</td><td><Text>{b.about.may}</Text></td>
      <td className="num" data-l="Today">{b.about.calls} allowed, {b.about.refused} blocked</td><td data-l="Used">{b.about.last_at ? when(b.about.last_at) : <span className="quiet">Not yet</span>}</td>
      <td className="act">{b.frozen_at ? <button className="link" disabled={busy} onClick={() => freeze({ computer: b.computer_id, bot: b.name, off: true }, `${b.name} can work again.`)}>Start again</button> : <button className="link" disabled={busy} onClick={() => freeze({ computer: b.computer_id, bot: b.name }, `${b.name} is stopped.`)}>Stop</button>}</td></tr>)}</tbody></table></div>}
    <details className="block fold"><summary>Set up a bot</summary>
      <p>Run these on the computer that holds your keys. If you have none yet, start with <Link href="/connect/computer/">Your computer</Link>. The gate works with OpenAI, Anthropic, Gemini, Stripe, GitHub and Notion.</p>
      <p><strong>1. Save the real key.</strong> It asks you to paste it, and it never leaves that computer.</p><Command>{`${keysTool} gate key stripe`}</Command>
      <p><strong>2. Add the bot and say what it may do.</strong> This one reads invoices and adds up to 50.00 USD a day to them. The amount is in cents.</p><Command>{`${keysTool} gate add billing stripe --read /v1/invoices --write /v1/invoiceitems --calls 200 --money 5000 --currency usd`}</Command>
      <p><strong>3. Give the bot the address and key it prints.</strong> That key only works through the gate on that computer.</p>
      <p><strong>To swap the real key,</strong> make a new one at the provider, run step 1 again, then delete the old one there. Every bot uses the new key from its next call.</p>
      <p><strong>To see what each bot did,</strong> run this. The full log stays on that computer.</p><Command>{`${keysTool} gate log`}</Command>
      <ul><li>Nothing can be deleted through the gate. Ask for that as an operation, so a person approves it.</li>
        <li>A bot that runs as the same user on that computer could read the real key from its file. Run it as another user or in a container.</li>
        <li>For AI providers the gate counts calls, not cost. Set a spending limit at the provider too.</li>
        <li>Gmail and other services that need a Google sign-in do not work through the gate yet.</li>
        <li>If the computer cannot reach Worlo for 10 minutes, the gate closes, because it could miss a freeze.</li></ul></details>

    {ask?.what === "limits" && <LimitsDialog agent={ask.a} accounts={d.accounts.map((a) => a.account)} close={() => setAsk(undefined)} done={async () => { setSaid("Saved."); await load(); }} />}
    {ask?.what === "renew" && <Dialog title="Change every key?" onClose={() => setAsk(undefined)}><p>Do this if a key may have leaked. The old keys of {count(able, "agent", "agents")} stop working right away, and each agent gets a new one by itself.</p>
      {fixed.length > 0 && <p>{count(fixed.length, "agent keeps its key", "agents keep their keys")} until you set up that computer again.</p>}<p>Your keys at Stripe, OpenAI and other services stay the same.</p>
      <div className="row"><button className="main" disabled={busy} onClick={() => renew("")}>Change every key</button><button onClick={() => setAsk(undefined)}>Cancel</button></div>{note}</Dialog>}
    {ask?.what === "freeze" && <Dialog title="Stop all agents?" onClose={() => setAsk(undefined)}><p>{count(running, "agent or bot stops", "agents and bots stop")} right away, and what they asked for is cancelled. Something that has already started will finish. People can keep working.</p><p>You can start them again one by one.</p>
      <div className="row"><button className="danger" disabled={busy} onClick={() => freeze({ all: true }, "All agents and bots are stopped.")}>Stop all agents</button><button onClick={() => setAsk(undefined)}>Cancel</button></div>{note}</Dialog>}
  </>;
}
