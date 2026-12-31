"use client";
import { useState } from "react";
import { api, useAction, useApi } from "../lib";
import { useAccount } from "../shell";

/** Makes a one-use code. The computer then makes each agent's key itself, so no key is ever shown or sent here. */
export function AgentCode({ code, set }: { code: string; set: (v: string) => void }) {
  const { account } = useAccount(), { busy, run, note } = useAction(), [name, setName] = useState("");
  const people = useApi<{ principals: { id: string; name: string; kind: string; disabled: boolean }[] }>(account.me.is_admin ? "/v1/principals" : null);
  if (!account.me.is_admin) return <p>Ask an administrator to open this page and create a code for you.</p>;
  if (code) return <p className="green" role="status">The code is in the command below. It works once, for an hour.</p>;
  return <form className="inline" onSubmit={(e) => { e.preventDefault(); const f = new FormData(e.currentTarget); run(async () => set((await api<{ code: string }>("POST", "/v1/agent-codes", { name, owner: String(f.get("owner")) })).code)); }}>
    <label>Name of the computer<input name="name" required maxLength={40} value={name} placeholder="Office Mac" autoComplete="off" onChange={(e) => setName(e.target.value)} /></label>
    <label>Owner<select name="owner" required defaultValue=""><option value="" disabled>Choose a person</option>
      {people.data?.principals.filter((p) => p.kind === "person" && !p.disabled).map((p) => <option key={p.id} value={p.id}>{p.name}{p.id === account.me.id ? " (you)" : ""}</option>)}</select>
      <span className="hint">The owner can never approve these agents’ requests. If you want to approve them yourself, choose someone else.</span></label>
    <div className="row"><button className="main" disabled={busy}>Create code</button></div>{note}{people.error && <p className="error">{people.error.message}</p>}</form>;
}
