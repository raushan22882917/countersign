"use client";
import { useState } from "react";
import { Loading, Secret, Text, api, useAction, useApi, when } from "../lib";
import { useAccount } from "../shell";

interface Principal { id: string; kind: string; name: string; email: string | null; groups: string[]; is_admin: boolean; disabled: boolean; owner: string | null; signin_keys: number; approval_keys: number; locked: boolean }
interface Lock { id: string; name: string; reason: string; started_by: string; started_at: string; lifted_at: string | null; lifts: number }

export default function People() {
  const { account } = useAccount();
  const { data, error, load } = useApi<{ principals: Principal[] }>("/v1/principals", 10_000);
  const locks = useApi<{ lockdowns: Lock[] }>("/v1/lockdowns", 10_000);
  const { busy, run, note } = useAction();
  const [adding, setAdding] = useState<"" | "person" | "agent">("");
  const [secret, setSecret] = useState<{ title: string; text: string; value: string }>();
  if (!data) return <Loading error={error} />;
  const people = data.principals.filter((p) => p.kind === "person"), agents = data.principals.filter((p) => p.kind === "agent");
  const open = locks.data?.lockdowns.filter((l) => !l.lifted_at) ?? [];
  const refresh = async () => { await load(); await locks.load(); };
  const actions = (p: Principal) => <td>{!p.disabled && p.id !== account.me.id && <span className="row">
    {!p.locked && <button className="link" disabled={busy} onClick={() => { const reason = prompt(`Lock ${p.name}? This cancels their requests, and two administrators must unlock them.\n\nReason:`); if (reason?.trim()) run(async () => { await api("POST", `/v1/principals/${p.id}/lockdown`, { reason }); await refresh(); }); }}>Lock</button>}
    <button className="link" disabled={busy} onClick={() => { if (confirm(`Turn off access for ${p.name}? This cannot be undone here.`)) run(async () => { await api("POST", `/v1/principals/${p.id}/disable`, {}); await refresh(); }); }}>Turn off</button></span>}</td>;
  const access = (p: Principal) => p.disabled ? "Turned off" : p.locked ? <span className="red">Locked</span> : p.kind === "agent" || p.signin_keys ? "Active" : <span className="amber">Invited</span>;

  return <>
    <div className="head"><h1>People and agents</h1><div className="row"><button onClick={() => setAdding("agent")}>Add agent</button><button className="main" onClick={() => setAdding("person")}>Add person</button></div></div>
    {note}
    {secret && <Secret title={secret.title} value={secret.value}>{secret.text}</Secret>}
    {adding && <form key={adding} className="block" onSubmit={(e) => {
      e.preventDefault();
      const f = new FormData(e.currentTarget), name = String(f.get("name"));
      run(async () => {
        if (adding === "person") {
          const o = await api<{ link: string }>("POST", "/v1/people", { name, email: String(f.get("email")), groups: String(f.get("groups")).split(",").map((s) => s.trim()).filter(Boolean), is_admin: f.get("admin") === "on" });
          setSecret({ title: `Link for ${name}`, text: "Send it privately. It works once, for 24 hours.", value: o.link });
        } else {
          const o = await api<{ token: string }>("POST", "/v1/agents", { name, owner: String(f.get("owner")) });
          setSecret({ title: `Token for ${name}`, text: "Copy it now. It is not shown again. It can ask for operations but cannot approve or run them. Next, open Connect and follow the guide for your agent.", value: o.token });
        }
        setAdding(""); await load();
      });
    }}>
      <h2>{adding === "person" ? "Add a person" : "Add an agent"}</h2>
      <label>Name<input name="name" required maxLength={100} /></label>
      {adding === "person" ? <><label>Email<input name="email" type="email" required /></label>
        <label>Groups<input name="groups" defaultValue="approvers" /><span className="hint">Separate with commas. “approvers” can decide requests once the executor accepts their key.</span></label>
        <label className="check"><input type="checkbox" name="admin" />Administrator</label></>
        : <label>Owner<select name="owner" required>{people.filter((p) => !p.disabled).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select><span className="hint">The owner answers for this agent and can never approve its requests.</span></label>}
      <div className="row"><button className="main" disabled={busy}>{adding === "person" ? "Create link" : "Create token"}</button><button type="button" onClick={() => setAdding("")}>Close</button></div>
    </form>}
    {open.length > 0 && <section><h2>Locked now</h2><div className="scroll"><table><thead><tr><th>Account</th><th>Reason</th><th>Locked by</th><th>Since</th><th>Unlock</th></tr></thead><tbody>
      {open.map((l) => <tr key={l.id}><td>{l.name}</td><td><Text>{l.reason}</Text></td><td>{l.started_by}</td><td className="num">{when(l.started_at)}</td>
        <td><button className="link" disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/lockdowns/${l.id}/lift`, {}); await refresh(); })}>Agree to unlock ({l.lifts} of 2)</button></td></tr>)}</tbody></table></div></section>}
    <h2>People</h2>
    <div className="scroll"><table><thead><tr><th>Name</th><th>Access</th><th>Groups</th><th>Role</th><th>Approval keys</th><th>Actions</th></tr></thead><tbody>
      {people.map((p) => <tr key={p.id}><td>{p.name}<br /><span className="quiet">{p.email}</span></td><td>{access(p)}</td><td>{p.groups.join(", ") || "None"}</td><td>{p.is_admin ? "Administrator" : "Member"}</td><td className="num">{p.approval_keys}</td>{actions(p)}</tr>)}</tbody></table></div>
    <h2>Agents</h2>
    {!agents.length ? <p className="quiet">No agents yet. Add one to let an AI tool ask for operations.</p> : <div className="scroll"><table><thead><tr><th>Name</th><th>Access</th><th>Owner</th><th>Actions</th></tr></thead><tbody>
      {agents.map((p) => <tr key={p.id}><td>{p.name}</td><td>{access(p)}</td><td>{p.owner}</td>{actions(p)}</tr>)}</tbody></table></div>}
  </>;
}
