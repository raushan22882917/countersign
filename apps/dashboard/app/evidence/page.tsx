"use client";
import { useState } from "react";
import { Loading, Text, api, useAction, useApi, when } from "../lib";

export default function Evidence() {
  const { data, error } = useApi<{ evidence: { seq: number; at: string; type: string; payload: string; hash: string }[] }>("/v1/evidence", 10_000);
  const policy = useApi<{ version: string; text: string }>("/v1/policy");
  const { busy, run, note } = useAction();
  const [result, setResult] = useState("");
  if (!data) return <Loading error={error} />;
  return <>
    <div className="head"><h1>Evidence</h1><div className="row"><a className="button" href="/v1/evidence?all=1" download>Export</a>
      <button className="main" disabled={busy} onClick={() => run(async () => { const o = await api<{ ok: boolean; entries: number; first_broken: number }>("GET", "/v1/evidence/verify"); setResult(o.ok ? `All ${o.entries} entries are intact.` : `Entry ${o.first_broken} was changed or removed.`); })}>Check integrity</button></div></div>
    <p>Each entry includes the fingerprint of the one before it, so a changed entry breaks the chain. Export regularly: someone with full control of the database could rebuild the whole chain.</p>
    {note}{result && <p role="status"><strong>{result}</strong></p>}
    <div className="scroll"><table><thead><tr><th>No.</th><th>Time</th><th>Event</th><th>Contents</th></tr></thead><tbody>
      {data.evidence.map((e) => <tr key={e.seq}><td className="num">{e.seq}</td><td className="num">{when(e.at)}</td><td style={{ whiteSpace: "nowrap" }}>{e.type}</td><td><details><summary>Show</summary><pre><Text>{e.payload}</Text></pre></details></td></tr>)}</tbody></table></div>
    {policy.data && <section className="block"><h2>Policy in use</h2><p className="quiet">{policy.data.version}. Changed by editing the policy file on the server.</p><pre>{policy.data.text}</pre></section>}
  </>;
}
