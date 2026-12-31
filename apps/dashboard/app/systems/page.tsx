"use client";
import { catalog, providers } from "@countersign/web/catalog";
import Link from "next/link";
import { SystemLogo, placeOf } from "../system";
import { Loading, useApi, when, type Executor } from "../lib";

export default function Systems() {
  const { data, error } = useApi<{ executors: Executor[] }>("/v1/catalog", 10_000);
  return <>
    <div className="head"><h1>Protected actions</h1></div>
    <p>These actions need a yes before they happen. <Link href="/connect/">Connect another app</Link> to protect more.</p>
    <details className="fold"><summary>What this does not stop</summary><p>Someone who can sign in to the app itself, or has another key for it, can still do these things there. Worlo cannot check that for you, so remove access that people and agents do not need.</p></details>
    {!data ? <Loading error={error} /> : !data.executors.length ? <div className="block"><h2>Nothing can run yet</h2><p>Set up the computer that holds your keys.</p><Link className="button" href="/connect/computer/">Your computer</Link></div> :
      data.executors.map((e) => <section key={e.id}>
        <h2>{e.own ? e.name : "Practice"} · <span className={e.online ? "green" : "red"}>{e.online ? "On" : `Off since ${when(e.last_seen_at)}`}</span></h2>
        {e.own && !Object.keys(e.accounts).length && <p>Nothing is connected on this computer yet. <Link href="/connect/">Choose an app</Link>.</p>}
        <div className="scroll" hidden={!Object.keys(e.accounts).length}><table className="stack"><thead><tr><th>Action</th><th>App</th><th>Account</th></tr></thead><tbody>
          {Object.entries(e.accounts).flatMap(([a, ts]) => ts.map((t) => <tr key={a + t}><td className="full"><strong>{catalog[t]?.title ?? t}</strong></td><td><Link className="named" href={`/system/?id=${catalog[t]?.provider ?? "sandbox"}`}><SystemLogo id={catalog[t]?.provider ?? "sandbox"} size={20} />{providers[catalog[t]?.provider ?? ""]}</Link></td><td>{placeOf(a)}</td></tr>))}
        </tbody></table></div></section>)}
  </>;
}
