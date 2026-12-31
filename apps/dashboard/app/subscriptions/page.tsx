"use client";
import Link from "next/link";
import { useState } from "react";
import { providers } from "@countersign/web/catalog";
import { Dialog, Loading, Text, api, useAction, useApi } from "../lib";
import { SystemLogo } from "../system";

interface Sub { id: string; name: string; provider: string; plan: string; price: number; currency: string; months: 1 | 12; renews_on: string; days: number; owner_id: string; owner: string; owner_gone: boolean }
interface Data { subscriptions: Sub[]; people: { id: string; name: string }[] }
const currencies = ["INR", "USD", "EUR", "GBP", "AED", "AUD", "CAD", "JPY", "SGD"];
const money = (n: number, currency: string) => new Intl.NumberFormat(undefined, { style: "currency", currency, maximumFractionDigits: Number.isInteger(n) ? 0 : 2 }).format(n);
const day = (d: string) => new Date(`${d}T00:00:00`).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });

function Edit({ s, people, close, done }: { s?: Sub; people: Data["people"]; close: () => void; done: () => Promise<void> }) {
  const { busy, run, note } = useAction();
  return <Dialog title={s ? `Change ${s.name}` : "Add a subscription"} onClose={close}><form onSubmit={(e) => { e.preventDefault(); const f = new FormData(e.currentTarget), v = (k: string) => String(f.get(k) ?? "");
    run(async () => { await api("POST", `/v1/subscriptions${s ? `/${s.id}` : ""}`, { name: v("name"), provider: v("provider"), plan: v("plan"), price: Number(v("price")), currency: v("currency"), months: Number(v("months")), renews_on: v("renews_on"), owner: v("owner") }); await done(); close(); }); }}>
    <div className="two-up"><label>Name<input name="name" required maxLength={60} defaultValue={s?.name} autoFocus autoComplete="off" /></label><label>Plan<input name="plan" maxLength={60} defaultValue={s?.plan} autoComplete="off" /></label>
      <label>Price<input name="price" type="number" min="0" max="100000000" step="0.01" required defaultValue={s?.price} /></label><label>Currency<select name="currency" defaultValue={s?.currency ?? "INR"}>{currencies.map((c) => <option key={c}>{c}</option>)}</select></label>
      <label>Paid<select name="months" defaultValue={s?.months ?? 1}><option value={1}>Every month</option><option value={12}>Every year</option></select></label><label>Next renewal<input name="renews_on" type="date" required defaultValue={s?.renews_on} /></label>
      <label>Responsible person<select name="owner" required defaultValue={s && !s.owner_gone ? s.owner_id : ""}><option value="" disabled>Choose</option>{people.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></label>
      <label>System in Worlo<select name="provider" defaultValue={s?.provider ?? ""}><option value="">None of these</option>{Object.entries(providers).filter(([k]) => k !== "sandbox").sort((a, b) => a[1].localeCompare(b[1])).map(([k, n]) => <option key={k} value={k}>{n}</option>)}</select></label></div>
    <p className="quiet">Leave out card numbers and sign-in details. Worlo does not need them.</p>
    <div className="row"><button className="main" disabled={busy}>{s ? "Save" : "Add"}</button><button type="button" onClick={close}>Cancel</button></div>{note}</form></Dialog>;
}

export default function Subscriptions() {
  const { data, error, load } = useApi<Data>("/v1/subscriptions", 30_000), { busy, run, note } = useAction();
  const [edit, setEdit] = useState<Sub | "new">(), [gone, setGone] = useState<Sub>();
  const head = <><div className="head"><h1>Subscriptions</h1>{data && <button className="main" onClick={() => setEdit("new")}>Add a subscription</button>}</div>
    <p>A list you keep yourself, so nobody is surprised by a renewal. Worlo does not read your bills, and it cannot pay for or cancel anything here.</p></>;
  if (!data) return <>{head}<Loading error={error} /></>;
  const totals = currencies.map((c) => [c, data.subscriptions.filter((s) => s.currency === c).reduce((t, s) => t + s.price * 12 / s.months, 0)] as const).filter(([, t]) => t > 0);
  return <>{head}{note}
    {!data.subscriptions.length ? <div className="block"><h2>Nothing listed yet</h2><p>Add what your company pays for. Administrators get a notification 14 days before each renewal.</p></div> : <>
      <dl className="stats flat">{totals.map(([c, t]) => <div key={c}><dt>About each month, {c}</dt><dd>{money(Math.round(t / 12), c)}</dd><span className="quiet">{money(Math.round(t), c)} a year</span></div>)}
        <div><dt>Renew in 14 days</dt><dd>{data.subscriptions.filter((s) => s.days <= 14).length}</dd><span className="quiet">of {data.subscriptions.length}</span></div></dl>
      <div className="scroll"><table className="stack"><thead><tr><th>Subscription</th><th>Price</th><th>Renews</th><th>Responsible</th><th><span className="hidden">Actions</span></th></tr></thead><tbody>{data.subscriptions.map((s) => <tr key={s.id}>
        <td className="full"><span className="named">{s.provider && <SystemLogo id={s.provider} size={20} />}<span>{s.provider ? <Link className="strong" href={`/system/?id=${s.provider}`}><Text>{s.name}</Text></Link> : <strong><Text>{s.name}</Text></strong>}{s.plan && <><br /><span className="quiet"><Text>{s.plan}</Text></span></>}</span></span></td>
        <td className="num">{money(s.price, s.currency)} {s.months === 1 ? "a month" : "a year"}</td><td className={s.days <= 14 ? "num amber" : "num"}>{day(s.renews_on)}{s.days <= 14 && (s.days === 0 ? ", today" : s.days === 1 ? ", tomorrow" : `, in ${s.days} days`)}</td>
        <td data-l="Responsible">{s.owner_gone ? <span className="red"><Text>{s.owner}</Text> has no access any more</span> : <Text>{s.owner}</Text>}</td>
        <td className="act"><span className="row"><button className="link" onClick={() => setEdit(s)}>Change</button><button className="link" onClick={() => setGone(s)}>Remove</button></span></td></tr>)}</tbody></table></div></>}
    {edit && <Edit s={edit === "new" ? undefined : edit} people={data.people} close={() => setEdit(undefined)} done={load} />}
    {gone && <Dialog title={`Remove ${gone.name} from the list?`} onClose={() => setGone(undefined)}><p>This does not cancel it. If you no longer want it, cancel it with the company that sells it.</p>
      <div className="row"><button className="danger" disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/subscriptions/${gone.id}/remove`, {}); await load(); setGone(undefined); })}>Remove from list</button><button onClick={() => setGone(undefined)}>Keep it</button></div></Dialog>}
  </>;
}
