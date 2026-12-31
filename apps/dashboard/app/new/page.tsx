"use client";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { Loading, api, useAction, useApi, type Executor } from "../lib";

export default function New() {
  const { data, error } = useApi<{ executors: Executor[] }>("/v1/catalog");
  const router = useRouter();
  const { busy, run, note } = useAction();
  const [choice, setChoice] = useState("");
  if (!data) return <Loading error={error} />;
  const options = data.executors.filter((e) => e.online).flatMap((e) => Object.entries(e.accounts).flatMap(([a, ts]) => ts.map((t) => ({ key: `${a}|${t}`, a, t }))));
  const picked = options.find((o) => o.key === choice);
  const op = picked && catalog[picked.t];
  return <>
    <div className="head"><h1>New request</h1></div>
    {!options.length ? <div className="block"><h2>No operations are available</h2><p>Connect an executor first.</p></div> :
      <form className="block" onSubmit={(e) => {
        e.preventDefault();
        const f = new FormData(e.currentTarget);
        run(async () => {
          const out = await api<{ request_id: string }>("POST", "/v1/intents", { type: picked!.t, account: picked!.a, justification: String(f.get("reason")), parameters: Object.fromEntries(op!.parameters.map((p) => [p.name, String(f.get(p.name)).trim()])) });
          router.push(`/request/?id=${out.request_id}`);
        });
      }}>
        <label>Operation<select required value={choice} onChange={(e) => setChoice(e.target.value)}><option value="">Choose one</option>
          {options.map((o) => <option key={o.key} value={o.key}>{catalog[o.t]!.title} ({providers[catalog[o.t]!.provider]}, {o.a})</option>)}</select></label>
        {op && <>
          <p className="hint">{op.effect} {op.reversible ? "This can be undone." : "This cannot be undone."}</p>
          {op.parameters.map((p) => <label key={choice + p.name}>{p.label}<input name={p.name} required autoComplete="off" spellCheck={false} /><span className="hint">For example, {p.example}</span></label>)}
          <label>Reason<textarea name="reason" required maxLength={500} rows={3} /><span className="hint">Approvers see this marked as not verified.</span></label>
          <div className="row"><button className="main" disabled={busy}>Ask for approval</button></div></>}
        {note}
      </form>}
  </>;
}
