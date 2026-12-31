"use client";
import { useEffect, useState } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { Icon } from "../icons";
import { Loading, Search, api, useAction, useApi } from "../lib";
import { SystemLogo } from "../system";

interface Rule { name: string; effect: string; approvals: number; groups: string[]; text: string }
interface Answer { allowed: boolean; rule?: { name: string; approvals: number; groups: string[] }; able?: number }
const plain: Record<string, string> = {
  sandbox: "Practice actions", "reversible-changes": "Changes that can be undone", "irreversible-changes": "Changes that cannot be undone", "no-admin-policies": "Giving an AWS role full administrator access",
};

export default function Policy() {
  const { data, error } = useApi<{ version: string; text: string; rules: Rule[] }>("/v1/policy");
  const head = <div className="head"><h1>Approval rules</h1></div>;
  if (!data) return <>{head}<Loading error={error} /></>;
  return <>{head}
    <p>Who must say yes, and to what. Anything not listed is always blocked.</p>
    <div className="scroll"><table className="stack"><thead><tr><th>For</th><th>Needs</th><th>Who can approve</th></tr></thead><tbody>
      {data.rules.map((r, i) => <tr key={r.name + i}><td className="full"><strong>{plain[r.name] ?? r.name}</strong></td>
        <td>{r.effect === "forbid" ? <span className="status red"><Icon name="stop" size={16} />Always blocked</span> : <span className="status"><Icon name="policy" size={16} />{r.approvals === 1 ? "1 person" : `${r.approvals} people`}</span>}</td>
        <td data-l="Who">{r.groups.join(", ") || "Nobody"}</td></tr>)}</tbody></table></div>
    <Check />
    <section className="block"><h2>Changing these rules</h2><p>For safety, they cannot be changed on this page, so someone who gets into your account cannot lower the number of approvals. The rules are in a file on your server.</p>
      <details className="fold"><summary>Technical details</summary><p className="quiet">Version in use: <code>{data.version}</code></p><p>Your own computer also keeps a minimum for each action. The stricter of the two always wins. If several rules match, the one that needs the most people wins.</p><pre className="code">{data.text}</pre></details></section>
  </>;
}

function Check() {
  const [find, setFind] = useState(""), [type, setType] = useState(""), [answer, setAnswer] = useState<Answer>();
  const [values, setValues] = useState<Record<string, string>>({});
  const { busy, run, note } = useAction();
  const op = catalog[type];
  useEffect(() => setAnswer(undefined), [type, values]);
  const words = find.toLowerCase().trim();
  const hits = words ? Object.entries(catalog).filter(([, o]) => `${o.title} ${providers[o.provider]}`.toLowerCase().includes(words)) : [];
  return <section className="block"><h2>Try it</h2><p>Pick an action to see who would have to approve it. Nothing is sent or changed.</p>
    {!op ? <><Search label="Search actions" value={find} set={setFind} />{words && (hits.length ? <ul className="picker small">{hits.slice(0, 8).map(([t, o]) => <li key={t}><button onClick={() => { setType(t); setValues(Object.fromEntries(o.parameters.map((p) => [p.name, p.example]))); }}><SystemLogo id={o.provider} size={20} /><span><strong>{o.title}</strong><span className="quiet">{providers[o.provider]}</span></span></button></li>)}</ul> : <p className="quiet">No action matches “{find}”.</p>)}</>
      : <form noValidate onSubmit={(e) => { e.preventDefault(); run(async () => setAnswer(await api<Answer>("POST", "/v1/policy/check", { type, account: `${op.provider}:example`, parameters: values }))); }}>
        <div className="chosen"><SystemLogo id={op.provider} size={28} /><span><strong>{op.title}</strong><span className="quiet">{providers[op.provider]}</span></span><button type="button" onClick={() => { setType(""); setFind(""); }}>Change</button></div>
        {op.parameters.map((p) => <label key={p.name}>{p.label}<input value={values[p.name] ?? ""} spellCheck={false} autoComplete="off" onChange={(e) => setValues({ ...values, [p.name]: e.target.value })} /></label>)}
        <div className="row"><button className="main" disabled={busy}>Check</button></div>
        {answer && <p role="status" className={`says ${answer.allowed ? "" : "red"}`}><Icon name={answer.allowed ? "policy" : "stop"} /><span>{answer.allowed ? `Needs ${answer.rule!.approvals === 1 ? "1 approval" : `${answer.rule!.approvals} approvals`} from ${answer.rule!.groups.join(" or ")}. If you asked, ${answer.able === 1 ? "1 other person" : `${answer.able} other people`} could approve.` : "Blocked. Nobody can even ask for this."}</span></p>}{note}</form>}
  </section>;
}
