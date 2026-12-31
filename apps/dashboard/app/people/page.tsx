"use client";
import { useState } from "react";
import Link from "next/link";
import { Loading, Secret, Text, api, useAction, useApi, when } from "../lib";
import { useAccount } from "../shell";
import { AskAccess, access, type Principal } from "./access";

interface Lock { id: string; name: string; reason: string; started_by: string; started_at: string; lifted_at: string | null; lifts: number }

export default function People() {
  const { account } = useAccount();
  const { data, error, load } = useApi<{ principals: Principal[] }>("/v1/principals", 10_000);
  const locks = useApi<{ lockdowns: Lock[] }>("/v1/lockdowns", 10_000);
  const { busy, run, note } = useAction();
  const [adding, setAdding] = useState<"" | "person" | "agent">("");
  const [secret, setSecret] = useState<{ title: string; text: string; value: string }>();
  const [ask, setAsk] = useState<{ what: "lock" | "off"; p: Principal }>();
  if (!data) return <><div className="head"><h1>People and agents</h1></div><Loading error={error} /></>;
  const people = data.principals.filter((p) => p.kind === "person"), agents = data.principals.filter((p) => p.kind === "agent");
  const open = locks.data?.lockdowns.filter((l) => !l.lifted_at) ?? [];
  const refresh = async () => { await load(); await locks.load(); };
  const actions = (p: Principal) => <td className="act">{!p.disabled && p.id !== account.me.id && <span className="row">
    {!p.locked && <button className="link" disabled={busy} onClick={() => { setAsk({ what: "lock", p }); }}>Lock</button>}
    <button className="link" disabled={busy} onClick={() => setAsk({ what: "off", p })}>Turn off</button></span>}</td>;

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
          setSecret({ title: `Key for ${name}`, text: "Copy it now. It is not shown again. With it, the agent can ask but never approve.", value: o.token });
        }
        setAdding(""); await load();
      });
    }}>
      <h2>{adding === "person" ? "Add a person" : "Add an agent"}</h2>
      <label>Name<input name="name" required maxLength={100} /></label>
      {adding === "person" ? <><label>Email<input name="email" type="email" required /></label>
        <label>Groups<input name="groups" defaultValue="approvers" /><span className="hint">People in “approvers” can say yes or no to requests. People in “security” can see the safety pages. Separate with commas.</span></label>
        <label className="check"><input type="checkbox" name="admin" />Administrator</label></>
        : <label>Owner<select name="owner" required>{people.filter((p) => !p.disabled).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select><span className="hint">The owner is responsible for this agent, and can never approve its requests.</span></label>}
      <div className="row"><button className="main" disabled={busy}>{adding === "person" ? "Create link" : "Create key"}</button><button type="button" onClick={() => setAdding("")}>Close</button></div>
    </form>}
    {open.length > 0 && <section><h2>Locked now</h2><div className="scroll"><table className="stack"><thead><tr><th>Account</th><th>Reason</th><th>Locked by</th><th>Since</th><th>Unlock</th></tr></thead><tbody>
      {open.map((l) => <tr key={l.id}><td><strong>{l.name}</strong></td><td><Text>{l.reason}</Text></td><td data-l="By">{l.started_by}</td><td className="num">{when(l.started_at)}</td>
        <td><button className="link" disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/lockdowns/${l.id}/lift`, {}); await refresh(); })}>Agree to unlock ({l.lifts} of 2)</button></td></tr>)}</tbody></table></div></section>}
    {ask && <AskAccess what={ask.what} p={ask.p} close={() => setAsk(undefined)} done={refresh} />}
    <h2>People</h2>
    <div className="scroll"><table className="stack"><thead><tr><th>Name</th><th>Status</th><th>Groups</th><th>Role</th><th>Set up to approve</th><th>Actions</th></tr></thead><tbody>
      {people.map((p) => <tr key={p.id}><td className="full"><Link className="strong" href={`/person/?id=${p.id}`}>{p.name}</Link><br /><span className="quiet">{p.email}</span></td><td>{access(p)}</td><td data-l="Groups">{p.groups.join(", ") || "None"}</td><td>{p.is_admin ? "Administrator" : "Member"}</td><td className="num" data-l="Set up to approve">{p.approval_keys ? "Yes" : "No"}</td>{actions(p)}</tr>)}</tbody></table></div>
    <h2>AI agents</h2>
    {!agents.length ? <p className="quiet">No AI agents yet.</p> : <div className="scroll"><table className="stack"><thead><tr><th>Name</th><th>Status</th><th>Owner</th><th>Actions</th></tr></thead><tbody>
      {agents.map((p) => <tr key={p.id}><td className="full"><Link className="strong" href={`/person/?id=${p.id}`}>{p.name}</Link></td><td>{access(p)}</td><td data-l="Owner">{p.owner}</td>{actions(p)}</tr>)}</tbody></table></div>}
  </>;
}
