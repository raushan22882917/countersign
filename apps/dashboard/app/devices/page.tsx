"use client";
import { useState } from "react";
import Link from "next/link";
import { Ago, Dialog, Loading, api, useAction, useApi } from "../lib";
import { useAccount } from "../shell";

interface Session { id: string; person_id: string; person: string; site: string; device: string; created_at: string | null; last_seen_at: string | null; expires_at: string; current: boolean }
interface Key { credential_id: string; site: string; fingerprint: string; created_at: string }

export default function Devices() {
  const { account, reload } = useAccount();
  const { data, error, load } = useApi<{ sessions: Session[]; keys: Key[]; notified_devices: number }>("/v1/sessions", 15_000);
  const { busy, run, note } = useAction();
  const [turnOff, setTurnOff] = useState<Key>();
  const [said, setSaid] = useState("");
  const head = <div className="head"><h1>Signed-in devices</h1></div>;
  if (!data) return <>{head}<Loading error={error} /></>;
  const mine = data.sessions.filter((s) => s.person_id === account.me.id), others = data.sessions.filter((s) => s.person_id !== account.me.id);
  const end = (s: Session) => run(async () => { await api("POST", `/v1/sessions/${s.id}/end`, {}); setSaid(`Signed out ${s.device || "that device"}.`); await load(); });
  const table = (rows: Session[], people: boolean) => <div className="scroll"><table className="stack"><thead><tr>{people && <th>Person</th>}<th>Device</th><th>Used for</th><th>Signed in</th><th>Last used</th><th><span className="hidden">Action</span></th></tr></thead><tbody>
    {rows.map((s) => <tr key={s.id}>{people && <td>{s.person}</td>}<td className="full"><strong>{s.device || "Unknown device"}</strong></td><td>{s.site === "approver" ? "Approvals" : "Dashboard"}</td><td data-l="Signed in"><Ago at={s.created_at} /></td><td data-l="Last used">{s.site === "approver" ? <span className="quiet">Ends within an hour</span> : <Ago at={s.last_seen_at} />}</td>
      <td className="act">{s.current ? <span className="green">This device</span> : <button className="link" disabled={busy} onClick={() => end(s)}>Sign out</button>}</td></tr>)}</tbody></table></div>;
  const keys = (site: string, none: string) => { const k = data.keys.filter((x) => x.site === site); return !k.length ? <p className="quiet">{none}</p> : <div className="scroll"><table className="stack"><thead><tr><th>Created</th><th>ID</th><th><span className="hidden">Action</span></th></tr></thead><tbody>
    {k.map((x) => <tr key={x.credential_id}><td className="full"><Ago at={x.created_at} /></td><td className="mono" title={x.fingerprint}>{x.fingerprint.slice(0, 16)}…</td><td className="act">{site === "dashboard" && k.length === 1 ? <span className="quiet">Your only one</span> : <button className="link" disabled={busy} onClick={() => setTurnOff(x)}>Turn off</button>}</td></tr>)}</tbody></table></div>; };
  return <>{head}
    <p>See a device you do not know? Sign it out. Lost your phone? Also turn off its approval sign-in below.</p>
    {note}{said && <p role="status" className="green">{said}</p>}
    <div className="head sub"><h2>Where you are signed in</h2>{mine.length > 1 && <button disabled={busy} onClick={() => run(async () => { await api("POST", "/v1/sessions/end-others", {}); setSaid("Signed out everywhere else."); await load(); })}>Sign out everywhere else</button>}</div>
    {table(mine, false)}
    <h2>Your fingerprint or face for approving</h2>{keys("approver", "None yet. Set one up from Phone app.")}
    <p className="quiet">{data.notified_devices === 1 ? "1 device gets" : `${data.notified_devices} devices get`} your notifications. <Link href="/phone/">Add a phone</Link>.</p>
    <h2>Your fingerprint or face for signing in</h2>{keys("dashboard", "None.")}
    {account.me.is_admin && <><h2>Everyone else signed in</h2>{others.length ? table(others, true) : <p className="quiet">Nobody else is signed in.</p>}</>}
    {turnOff && <Dialog title="Turn this off?" onClose={() => setTurnOff(undefined)}>
      <p>{turnOff.site === "approver" ? "It can no longer approve or deny anything, your approval pages are signed out, and your phones stop getting notifications." : "It can no longer sign in here, and your other devices are signed out."} This cannot be undone, but you can set it up again.</p>
      <div className="code">{turnOff.fingerprint}</div>
      <div className="row"><button className="danger" disabled={busy} onClick={() => { const k = turnOff; setTurnOff(undefined); run(async () => { await api("POST", "/v1/me/keys/revoke", { credential_id: k.credential_id }); setSaid("It is turned off."); await load(); await reload(); }); }}>Turn off</button><button autoFocus onClick={() => setTurnOff(undefined)}>Keep it</button></div></Dialog>}
  </>;
}
