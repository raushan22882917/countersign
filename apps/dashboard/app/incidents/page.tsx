"use client";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { Dialog, Loading, Search, Tabs, api, useAction, useApi, useSettled } from "../lib";
import { IncidentTable, StopButton, type Incident } from "../safety";

function Report({ close }: { close: () => void }) {
  const { busy, run, note } = useAction(), router = useRouter();
  return <Dialog title="Report a problem" onClose={close}><form onSubmit={(e) => { e.preventDefault(); const f = new FormData(e.currentTarget), v = (k: string) => String(f.get(k) ?? ""); run(async () => { const o = await api<{ id: string }>("POST", "/v1/incidents", { title: v("title"), detail: v("detail"), severity: v("severity") }); router.push(`/incident/?id=${o.id}`); }); }}>
    <label>What happened<input name="title" required maxLength={120} autoFocus autoComplete="off" /></label>
    <label>How serious is it?<select name="severity" defaultValue="medium"><option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option></select></label>
    <label>Details<textarea name="detail" rows={4} maxLength={2000} /><span className="hint">Do not write passwords or keys here.</span></label>
    <div className="row"><button className="main" disabled={busy}>Report</button><button type="button" onClick={close}>Cancel</button></div>{note}</form></Dialog>;
}

export default function Incidents() {
  const [state, setState] = useState<"open" | "resolved">("open"), [text, setText] = useState(""), [adding, setAdding] = useState(false);
  const q = useSettled(text.trim());
  const { data, error } = useApi<{ incidents: Incident[] }>(`/v1/incidents?${new URLSearchParams({ state, q })}`, 5000);
  return <>
    <div className="head"><h1>Alerts</h1><div className="row"><StopButton /><button className="main" onClick={() => setAdding(true)}>Report a problem</button></div></div>
    <p>Worlo tells you here when something looks wrong. You can also report a problem yourself.</p>
    <div className="tools"><Tabs label="Status" value={state} set={setState} options={[["open", "Open"], ["resolved", "Solved"]]} /><Search label="Search alerts" value={text} set={setText} /></div>
    {!data ? <Loading error={error} /> : data.incidents.length ? <IncidentTable rows={data.incidents} /> : <div className="block"><h2>{q ? "Nothing matches" : state === "open" ? "No open alerts" : "Nothing solved yet"}</h2><p>{q ? "Try another word." : "New ones appear here on their own."}</p></div>}
    {adding && <Report close={() => setAdding(false)} />}
  </>;
}
