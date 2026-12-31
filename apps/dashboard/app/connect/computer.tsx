"use client";
import Link from "next/link";
import { useState } from "react";
import { api, Dialog, useAction, when, type Executor } from "../lib";
import { useAccount } from "../shell";
import { Download } from "../agents/download";
import { Command, keysTool, ownOf, Problems, Step, Steps, Top, type Status } from "./parts";

function Remove({ e, load, close }: { e: Executor; load: () => Promise<void>; close: () => void }) {
  const { busy, run, note } = useAction();
  return <Dialog title={`Remove ${e.name}?`} onClose={close}>
    <p>It stops getting requests at once. Its keys stay on that computer, so if it was lost or stolen, also delete those keys at each provider.</p>
    <div className="row"><button className="danger" disabled={busy} onClick={() => run(async () => { await api("POST", `/v1/executors/${e.id}/remove`, {}); await load(); close(); })}>Remove</button><button disabled={busy} onClick={close}>Keep it</button></div>{note}
  </Dialog>;
}

/** Each computer that holds keys, with its state. */
export function Computers({ s, load }: { s: Status; load: () => Promise<void> }) {
  const { account } = useAccount();
  const [gone, setGone] = useState<Executor>();
  const own = ownOf(s);
  if (!own.length) return null;
  return <><ul className="places">{own.map((e) => { const n = Object.keys(e.accounts).length; return <li key={e.id}><strong>{e.name}</strong>
    <span className={e.online ? "green" : "amber"}>{e.online ? "Online" : e.last_seen_at ? `Offline, last heard ${when(e.last_seen_at)}` : "Not heard from yet"}</span>
    <span className="quiet">{n === 0 ? "Nothing connected" : n === 1 ? "1 connection" : `${n} connections`} · {e.trusted_keys ? `trusts ${e.trusted_keys} ${e.trusted_keys === 1 ? "approver" : "approvers"}` : "trusts nobody yet"}</span>
    {account.me.is_admin && <button className="link" onClick={() => setGone(e)}>Remove</button>}</li>; })}</ul>{gone && <Remove e={gone} load={load} close={() => setGone(undefined)} />}</>;
}

/** The computer that keeps the keys, so Worlo never has to. */
export function Computer({ s, load }: { s: Status; load: () => Promise<void> }) {
  const { account } = useAccount();
  const { busy, run, note } = useAction();
  const [code, setCode] = useState("");
  const own = ownOf(s), online = own.filter((e) => e.online).length;
  return <Top name="Your computer" logos={["computer"]} status={own.length ? <span className={online ? "green" : "amber"}>{online} of {own.length} online</span> : <span className="quiet">Not set up</span>}>
    <p>Your keys stay on a computer you own, and Worlo never gets them. A small program there checks each approval and then does that one thing.</p>
    <Computers s={s} load={load} />
    <Steps>
      <Step title="Choose the computer"><p>Pick a Mac or Linux computer that is on when you need it. While it is off or asleep, requests for its apps cannot run.</p>
        <p className="amber">Do not use one where coding agents work, if you can avoid it. An agent that runs as you can read your files, and so could read these keys and skip approval.</p></Step>
      <Step title="Create a code">{!account.me.is_admin ? <p>Ask an administrator for a code.</p> : code ? <p className="green">The code is in the command below. It works once, for 24 hours. Do not share it.</p> :
        <form className="inline" onSubmit={(e) => { e.preventDefault(); const name = String(new FormData(e.currentTarget).get("name")); run(async () => setCode((await api<{ code: string }>("POST", "/v1/executors/invites", { name })).code)); }}>
          <label>Name of the computer<input name="name" required maxLength={60} placeholder="Office Mac" autoComplete="off" /></label>
          <div className="row"><button className="main" disabled={busy}>Create code</button></div>{note}</form>}</Step>
      <Step title="Run this on that computer"><Download program="worlo-keys" run={`join --url {origin} --code ${code || "CODE"}`} ready={!!code} />
        <p>It then runs quietly in the background each time you log in.</p></Step>
      <Step title="Choose who may approve"><p>Your computer trusts nobody until you say so. Follow <Link href="/connect/approvers/">the approvers guide</Link>.</p></Step>
      <Step title="Connect an app"><p>Open its guide under <Link href="/connect/">Connect</Link>. It ends with one command for this computer, which asks for the key and tests it.</p></Step>
    </Steps>
    <details className="fold"><summary>What leaves your computer</summary>
    <ul>
      <li>A key goes only to the system it belongs to, such as GitHub.</li>
      <li>Worlo gets the names of your connections, the facts approvers need to see, such as a database’s size, and the result of each operation.</li>
      <li>Everything is kept in <code>~/.worlo-keys</code>, which only your user account can open. Leave that folder out of shared backups.</li>
      <li>The program only calls out, so you do not have to open anything in your firewall.</li></ul></details>
    <Problems rows={[
      ["This code does not work", "It works once, for 24 hours. Create a new one here. Your connections are kept."],
      ["It shows as offline", <><p>Check that the computer is awake and online, then run this on it:</p><Command key="a">{`${keysTool} install`}</Command></>],
      ["The clock on this computer is wrong", "Turn on automatic date and time in its settings."],
      ["You want to stop using it", <><p>Run this on it, then remove it here:</p><Command key="b">{`${keysTool} leave`}</Command></>]]} />
  </Top>;
}
