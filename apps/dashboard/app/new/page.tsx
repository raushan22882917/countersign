"use client";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { catalog, providers } from "@countersign/web/catalog";
import { Icon } from "../icons";
import { Loading, Search, api, useAction, useApi, useSettled, type Executor, type Req } from "../lib";
import { SystemLogo, accountOf } from "../system";

export default function Page() { return <Suspense fallback={<Loading />}><New /></Suspense>; }

interface Answer { allowed: boolean; rule?: { approvals: number; groups: string[] }; able?: number }

function New() {
  const from = useSearchParams().get("from");
  const { data, error } = useApi<{ executors: Executor[] }>("/v1/catalog", 15_000);
  const { data: old } = useApi<Req>(from ? `/v1/requests/${encodeURIComponent(from)}` : null);
  const router = useRouter();
  const { busy, run, note } = useAction();
  const [find, setFind] = useState("");
  const [choice, setChoice] = useState<{ a: string; t: string }>();
  const [values, setValues] = useState<Record<string, string>>({});
  const [left, setLeft] = useState<Record<string, boolean>>({});
  const [reason, setReason] = useState("");
  const [answer, setAnswer] = useState<Answer>();
  const filled = useRef(false);
  useEffect(() => { if (old && !filled.current) { filled.current = true; setChoice({ a: old.account, t: old.type }); setValues(old.parameters); setReason(old.justification); } }, [old]);
  const op = choice && catalog[choice.t];
  const good = (name: string) => { const p = op?.parameters.find((x) => x.name === name); return !!p && new RegExp(p.pattern).test((values[name] ?? "").trim()); };
  const ready = !!op && op.parameters.every((p) => good(p.name));
  const body = ready ? JSON.stringify({ type: choice.t, account: choice.a, parameters: Object.fromEntries(op.parameters.map((p) => [p.name, values[p.name]!.trim()])) }) : "";
  const asked = useSettled(body, 350);
  useEffect(() => {
    setAnswer(undefined);
    if (!asked) return;
    const c = new AbortController();
    api<Answer>("POST", "/v1/policy/check", JSON.parse(asked), c.signal).then(setAnswer, () => {});
    return () => c.abort();
  }, [asked]);
  const head = <><p className="crumb"><Link href="/requests/">Requests</Link></p><div className="head"><h1>New request</h1></div></>;
  if (!data) return <>{head}<Loading error={error} /></>;
  const options = data.executors.filter((e) => e.online).flatMap((e) => Object.entries(e.accounts).flatMap(([a, ts]) => ts.filter((t) => catalog[t]).map((t) => ({ a, t }))));
  if (!options.length) return <>{head}<div className="block"><h2>Nothing to choose yet</h2><p>Your computer is off, or no app is connected.</p><Link className="button" href="/connect/">Open Connect</Link></div></>;
  if (!choice || !op) {
    const words = find.toLowerCase().trim();
    const shown = options.filter((o) => `${catalog[o.t]!.title} ${providers[catalog[o.t]!.provider]} ${o.a}`.toLowerCase().includes(words));
    return <>{head}<p>Choose what should happen. Nothing happens until someone else says yes.</p>
      {options.length > 6 && <div className="tools"><Search label="Search actions" value={find} set={setFind} /></div>}
      {!shown.length ? <p className="quiet">No action matches “{find}”.</p> : <ul className="picker">{shown.map((o) => <li key={o.a + o.t}><button onClick={() => setChoice(o)}><SystemLogo id={catalog[o.t]!.provider} /><span><strong>{catalog[o.t]!.title}</strong><span className="quiet">{accountOf(o.a)}</span></span><span className="quiet undo">{catalog[o.t]!.reversible ? "Can be undone" : "Cannot be undone"}</span></button></li>)}</ul>}
      <p className="quiet">Only connected apps are listed. <Link href="/connect/">Connect another</Link>.</p></>;
  }
  return <>{head}
    <form className="block" noValidate onSubmit={(e) => {
      e.preventDefault();
      setLeft(Object.fromEntries([...op.parameters.map((p) => [p.name, true]), ["reason", true]]));
      if (!ready || !reason.trim()) { (e.currentTarget.querySelector("[aria-invalid=true]") as HTMLElement | null)?.focus(); return; }
      run(async () => {
        const out = await api<{ request_id: string }>("POST", "/v1/intents", { ...JSON.parse(body), justification: reason.trim() });
        router.push(`/request/?id=${out.request_id}`);
      });
    }}>
      <div className="chosen"><SystemLogo id={op.provider} size={28} /><span><strong>{op.title}</strong><span className="quiet">{accountOf(choice.a)}</span></span><button type="button" onClick={() => { setChoice(undefined); setValues({}); setLeft({}); }}>Change</button></div>
      <p>{op.effect} {op.reversible ? "This can be undone." : <strong>This cannot be undone.</strong>}</p>
      {op.parameters.map((p) => { const wrong = left[p.name] && !good(p.name); return <label key={choice.t + p.name}>{p.label}
        <input value={values[p.name] ?? ""} autoComplete="off" autoCapitalize="off" spellCheck={false} aria-invalid={wrong || undefined} onChange={(e) => setValues({ ...values, [p.name]: e.target.value })} onBlur={(e) => e.target.value && setLeft((x) => ({ ...x, [p.name]: true }))} />
        <span className={wrong ? "error" : "hint"}>{wrong ? (values[p.name]?.trim() ? `This does not look right. For example, ${p.example}` : `Enter this. For example, ${p.example}`) : `For example, ${p.example}`}</span></label>; })}
      <label>Reason<textarea value={reason} maxLength={500} rows={3} aria-invalid={(left.reason && !reason.trim()) || undefined} onChange={(e) => setReason(e.target.value)} />
        <span className={left.reason && !reason.trim() ? "error" : "hint"}>{left.reason && !reason.trim() ? "Say why this is needed." : "Your approvers will read this."}</span></label>
      {answer && <p className={`says ${answer.allowed && answer.able! >= answer.rule!.approvals ? "" : "amber"}`} role="status"><Icon name={answer.allowed && answer.able! >= answer.rule!.approvals ? "policy" : "warn"} />
        <span>{!answer.allowed ? "Your approval rules block this." : `Needs ${answer.rule!.approvals === 1 ? "1 approval" : `${answer.rule!.approvals} approvals`} from ${answer.rule!.groups.join(" or ")}. ${answer.able === 0 ? "Nobody except you can approve it yet, so it would run out of time." : answer.able! < answer.rule!.approvals ? `Only ${answer.able} other ${answer.able === 1 ? "person" : "people"} can approve, so it would run out of time.` : `${answer.able} other ${answer.able === 1 ? "person" : "people"} can approve it.`}`}</span></p>}
      <div className="row"><button className="main" disabled={busy || answer?.allowed === false}>{busy ? "Asking…" : "Ask for approval"}</button></div>{note}
    </form></>;
}
