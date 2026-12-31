"use client";
import { catalog, providers } from "@countersign/web/catalog";
import Link from "next/link";
import { Loading, useApi, when, type Executor } from "../lib";

export default function Systems() {
  const { data, error } = useApi<{ executors: Executor[] }>("/v1/catalog", 10_000);
  return <>
    <p><Link href="/connect/">All connections</Link></p>
    <div className="head"><h1>What the executor can run</h1></div>
    <p>An operation is only blocked for real if nobody holds another credential that can do it. Countersign cannot check that for you yet, so every real system shows as not tested.</p>
    {!data ? <Loading error={error} /> : !data.executors.length ? <div className="block"><h2>No executors</h2><p>Add one with the steps in the README.</p></div> :
      data.executors.map((e) => <section key={e.id}>
        <h2>{e.name} · <span className={e.online ? "green" : "red"}>{e.online ? "Connected" : `Offline since ${when(e.last_seen_at)}`}</span></h2>
        <p className="quiet">{e.trusted_keys} trusted approver {e.trusted_keys === 1 ? "key" : "keys"} · version {e.version}</p>
        <div className="scroll"><table><thead><tr><th>Operation</th><th>System</th><th>Account</th><th>Other ways in</th></tr></thead><tbody>
          {Object.entries(e.accounts).flatMap(([a, ts]) => ts.map((t) => <tr key={a + t}><td>{catalog[t]?.title ?? t}</td><td>{providers[catalog[t]?.provider ?? ""]}</td><td>{a}</td>
            <td>{catalog[t]?.provider === "sandbox" ? <span className="quiet">Practice only</span> : <span className="amber">Not tested</span>}</td></tr>))}
        </tbody></table></div></section>)}
  </>;
}
