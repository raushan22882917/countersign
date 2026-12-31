"use client";
import Link from "next/link";
import { useState } from "react";
import { Loading, Search, Tabs, Text, api, useAction, useApi, useSettled, when } from "../lib";
import { summary, words, type Entry } from "../events";

interface Result { evidence: Entry[]; more: boolean; names: Record<string, string> }
type Kind = "" | "safety" | "requests" | "access" | "signins";
export default function Evidence() {
  const [kind, setKind] = useState<Kind>(""), [text, setText] = useState("");
  const q = useSettled(text.trim());
  const path = `/v1/evidence?${new URLSearchParams({ kind, q })}`;
  const { data, error } = useApi<Result>(path, 10_000);
  const [older, setOlder] = useState<{ path: string; list: Entry[]; more: boolean }>();
  const { busy, run, note } = useAction();
  const [result, setResult] = useState<{ ok: boolean; text: string }>();
  const extra = older?.path === path ? older : undefined;
  const last = extra?.list.at(-1)?.seq ?? data?.evidence.at(-1)?.seq ?? 0;
  const firstSeqs = new Set(data?.evidence.map((e) => e.seq));
  const rows = [...(data?.evidence ?? []), ...(extra?.list ?? []).filter((e) => !firstSeqs.has(e.seq))].sort((a, b) => b.seq - a.seq);
  return <>
    <div className="head"><h1>History</h1><div className="row"><a className="button" href="/v1/evidence?all=1" download>Download</a>
      <button className="main" disabled={busy} onClick={() => run(async () => { const o = await api<{ ok: boolean; entries: number; first_broken: number }>("GET", "/v1/evidence/verify"); setResult({ ok: o.ok, text: o.ok ? `All ${o.entries} entries are intact. Nothing was changed.` : `Entry ${o.first_broken} was changed or removed.` }); })}>Check nothing was changed</button></div></div>
    <p>Everything that happened in Worlo, newest first.</p><details className="fold"><summary>How this is protected</summary><p>Each entry is tied to the one before it, so a changed entry shows. Someone with full control of the server could still rebuild the whole list, so download a copy regularly.</p></details>
    {note}{result && <p role="status" className={result.ok ? "green" : "red"}><strong>{result.text}</strong></p>}
    <div className="tools"><Tabs label="Kind" value={kind} set={setKind} options={[["", "All"], ["requests", "Requests"], ["access", "Access"], ["safety", "Safety"], ["signins", "Sign-ins"]]} /><Search label="Search history" value={text} set={setText} /></div>
    {!data ? <Loading error={error} /> : !rows.length ? <p className="quiet">Nothing matches.</p> : <>
      <div className="scroll"><table className="stack"><thead><tr><th>Time</th><th>What happened</th><th>Details</th><th>Full record</th></tr></thead><tbody>
        {rows.map((e) => { const id = (JSON.parse(e.payload) as { request?: string }).request; return <tr key={e.seq}><td className="num">{when(e.at)}</td><td className="nowrap"><strong>{words[e.type] ?? e.type}</strong></td>
          <td className="full"><Text>{summary(e, data.names).replace("Sandbox executor", "Practice computer")}</Text>{id && <> <Link href={`/request/?id=${id}`}>Open request</Link></>}</td><td><details><summary>Show</summary><pre><Text>{`entry ${e.seq}, ${e.type}\n${JSON.stringify(JSON.parse(e.payload), null, 2)}\nfingerprint ${e.hash}`}</Text></pre></details></td></tr>; })}</tbody></table></div>
      {(extra ?? data).more && <button disabled={busy} onClick={() => run(async () => { const o = await api<Result>("GET", `${path}&before=${last}`); setOlder({ path, list: [...(extra?.list ?? []), ...o.evidence], more: o.more }); })}>{busy ? "Loading…" : "Show older"}</button>}</>}
  </>;
}
