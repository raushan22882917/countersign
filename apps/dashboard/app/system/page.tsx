"use client";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { useStatus } from "../connect/parts";
import { Loading, useApi, type Req } from "../lib";
import { RequestTable } from "../list";
import { Risk } from "../safety";
import { SystemLogo, placeOf } from "../system";

export default function Page() { return <Suspense fallback={<Loading />}><System /></Suspense>; }

function System() {
  const id = useSearchParams().get("id") ?? "", known = Object.hasOwn(providers, id);
  const { data, error } = useStatus();
  const { data: recent } = useApi<{ requests: Req[] }>(known ? `/v1/requests?limit=10&system=${id}` : null, 10_000);
  if (!known) return <div className="block"><h1>App not found</h1><Link className="button" href="/systems/">See all protected actions</Link></div>;
  if (!data) return <Loading error={error} />;
  const places = data.executors.flatMap((e) => Object.entries(e.accounts).filter(([a]) => a.startsWith(`${id}:`)).map(([a, types]) => ({ e, a, types })));
  const ready = new Set(places.flatMap((p) => p.types)), ops = Object.entries(catalog).filter(([, o]) => o.provider === id);
  return <>
    <p className="crumb"><Link href="/systems/">Protected actions</Link></p>
    <div className="head guide"><SystemLogo id={id} size={36} /><div className="grow"><h1>{providers[id]}</h1><span className={places.length ? "green" : "quiet"}>{places.length === 0 ? "Not connected" : places.length === 1 ? "1 account connected" : `${places.length} accounts connected`}</span></div>
      {id !== "sandbox" && <Link className="button" href={`/connect/${id}/`}>{places.length ? "Open the guide" : "Connect"}</Link>}</div>
    {places.length > 0 && <><h2>Accounts</h2><div className="scroll"><table className="stack"><thead><tr><th>Account</th><th>Key is kept on</th><th>Status</th></tr></thead><tbody>{places.map(({ e, a }) => <tr key={e.id + a}><td className="full"><strong>{placeOf(a)}</strong></td><td>{e.own ? e.name : "No key needed"}</td><td className={e.online ? "green" : "amber"}>{e.online ? "On" : "Off"}</td></tr>)}</tbody></table></div></>}
    <h2>What Worlo can protect here</h2><p>Only these actions wait for a yes. Worlo does not see other changes, or what people do directly in {providers[id]}.</p>
    <div className="scroll"><table className="stack"><thead><tr><th>Action</th><th>Risk</th><th>Can it be undone?</th><th>Status</th></tr></thead><tbody>{ops.map(([t, o]) => <tr key={t}><td className="full"><strong>{o.title}</strong></td><td><Risk type={t} /></td><td data-l="Can be undone">{o.reversible ? "Yes" : "No"}</td><td>{ready.has(t) ? <span className="green">Ready</span> : <span className="quiet">Not connected</span>}</td></tr>)}</tbody></table></div>
    <h2>Latest requests</h2>{!recent ? <Loading /> : recent.requests.length ? <RequestTable rows={recent.requests} /> : <p className="quiet">None yet.</p>}
  </>;
}
