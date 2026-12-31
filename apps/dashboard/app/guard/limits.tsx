"use client";
import { useState } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { accountOf } from "../system";
import { Dialog, api, useAction } from "../lib";

export interface Limits { accounts: string[] | null; types: string[] | null; per_day: number; money: number }

/** What an agent's limits come to, in a few words. */
export function limitWords(l: Limits | null): string {
  if (!l) return "None";
  const out: string[] = [];
  if (l.accounts?.length) out.push(l.accounts.length === 1 ? `Only ${accountOf(l.accounts[0]!)}` : `Only ${l.accounts.length} accounts`);
  if (l.types?.length) out.push(`${l.types.length} ${l.types.length === 1 ? "action" : "actions"}`);
  if (l.per_day) out.push(`${l.per_day} requests a day`);
  if (l.money) out.push(`${l.money} in refunds a day`);
  return out.join(", ") || "None";
}

export function LimitsDialog({ agent, accounts, close, done }: { agent: { id: string; name: string; limits: Limits | null }; accounts: string[]; close: () => void; done: () => Promise<void> }) {
  const l = agent.limits, { busy, run, note } = useAction();
  const [some, setSome] = useState(!!l?.accounts?.length), [picked, setPicked] = useState(l?.accounts ?? []);
  const [few, setFew] = useState(!!l?.types?.length), [types, setTypes] = useState(l?.types ?? []);
  const all = [...new Set([...accounts, ...picked])].sort(), systems = new Set((some ? picked : all).map((a) => a.split(":")[0]!));
  const ops = Object.entries(catalog).filter(([t, o]) => systems.has(o.provider) || types.includes(t));
  const flip = (list: string[], v: string) => list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
  // An empty list would mean everything, so it can never be saved by accident.
  const empty = (some && !picked.length) || (few && !types.length);
  return <Dialog title={`Limits for ${agent.name}`} onClose={close}><form onSubmit={(e) => {
    e.preventDefault(); const f = new FormData(e.currentTarget);
    run(async () => { await api("POST", `/v1/agents/${agent.id}/limits`, { accounts: some ? picked : [], types: few ? types : [], per_day: Number(f.get("per_day")) || 0, money: Number(f.get("money")) || 0 }); await done(); close(); });
  }}>
    <p>Choose what this agent can ask for. You still approve each request.</p>
    <label>Which accounts?<select value={some ? "some" : "all"} onChange={(e) => setSome(e.target.value === "some")}><option value="all">All of them</option><option value="some">Only these accounts</option></select></label>
    {some && <fieldset><legend className="hidden">Accounts</legend>{all.map((a) => <label key={a} className="check"><input type="checkbox" checked={picked.includes(a)} onChange={() => setPicked(flip(picked, a))} />{accountOf(a)}</label>)}{!all.length && <p className="quiet">No account is connected yet.</p>}</fieldset>}
    <label>Which actions?<select value={few ? "some" : "all"} onChange={(e) => setFew(e.target.value === "some")}><option value="all">All of them</option><option value="some">Only these actions</option></select></label>
    {few && <fieldset><legend className="hidden">Actions</legend>{ops.map(([t, o]) => <label key={t} className="check"><input type="checkbox" checked={types.includes(t)} onChange={() => setTypes(flip(types, t))} />{providers[o.provider] ?? o.provider}: {o.title}</label>)}{!ops.length && <p className="quiet">Choose an account first.</p>}</fieldset>}
    <label>How many requests a day?<input name="per_day" type="number" min={0} max={10000} step={1} defaultValue={l?.per_day ?? 0} /><span className="hint">0 means no limit.</span></label>
    <label>How much money in refunds a day?<input name="money" type="number" min={0} max={1e9} step="0.01" defaultValue={l?.money ?? 0} /><span className="hint">0 means no limit. Different currencies are simply added together.</span></label>
    {empty && <p className="amber">Choose at least one, or choose “All of them”.</p>}
    <div className="row"><button className="main" disabled={busy || empty}>Save</button><button type="button" onClick={close}>Cancel</button></div>{note}</form></Dialog>;
}
