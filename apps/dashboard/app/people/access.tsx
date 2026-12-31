"use client";
import { useState } from "react";
import { Dialog, api, useAction } from "../lib";

export interface Principal { id: string; kind: string; name: string; email: string | null; groups: string[]; is_admin: boolean; disabled: boolean; owner: string | null; owner_id: string | null; signin_keys: number; approval_keys: number; locked: boolean; created_at: string; paused_until: string | null; frozen_at: string | null; renews: boolean }

export const access = (p: Principal) => p.disabled ? "Turned off" : p.locked ? <span className="red">Locked</span> : p.frozen_at ? <span className="red">Stopped</span> : p.paused_until ? <span className="amber">Paused</span> : p.kind === "agent" || p.signin_keys ? "Active" : <span className="amber">Invited</span>;

/** Asks before locking an account or turning it off. */
export function AskAccess({ what, p, close, done }: { what: "lock" | "off"; p: Principal; close: () => void; done: () => Promise<void> }) {
  const { busy, run, note } = useAction(), [reason, setReason] = useState("");
  return <Dialog title={what === "lock" ? `Lock ${p.name}?` : `Turn off access for ${p.name}?`} onClose={close}>
    <p>{what === "lock" ? "This signs them out and cancels their waiting requests at once. Two other administrators must agree to unlock it." : "They lose access right away and their waiting requests are cancelled. You cannot undo this."}</p>
    {what === "lock" && <label className="field">Reason<input autoFocus value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} /></label>}
    <div className="row"><button className="danger" disabled={busy || (what === "lock" && !reason.trim())} onClick={() => run(async () => { await (what === "lock" ? api("POST", `/v1/principals/${p.id}/lockdown`, { reason }) : api("POST", `/v1/principals/${p.id}/disable`, {})); await done(); close(); })}>{what === "lock" ? "Lock now" : "Turn off"}</button>
      <button disabled={busy} onClick={close}>Cancel</button></div>{note}</Dialog>;
}
