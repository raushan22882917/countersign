"use client";
import Link from "next/link";
import { catalog } from "@countersign/web/catalog";
import { Loading, State, Text, api, useAction, useApi, when, type Executor, type Req } from "./lib";
import { useAccount } from "./shell";

const open = ["preparing", "pending", "approved", "executing"];

export default function Requests() {
  const { data, error } = useApi<{ requests: Req[] }>("/v1/requests", 4000);
  return <>
    <div className="head"><h1>Requests</h1><Link className="button main" href="/new/">New request</Link></div>
    <Setup />
    {!data ? <Loading error={error} /> : !data.requests.length
      ? <div className="block"><h2>No requests yet</h2><p>When a person or agent asks to run a protected operation, it appears here.</p></div>
      : <>
        <Table title="Waiting" rows={data.requests.filter((r) => open.includes(r.state))} empty="Nothing is waiting." />
        <Table title="Finished" rows={data.requests.filter((r) => !open.includes(r.state))} empty="Nothing has finished yet." />
      </>}
  </>;
}

function Table({ title, rows, empty }: { title: string; rows: Req[]; empty: string }) {
  return <section><h2>{title}</h2>{!rows.length ? <p className="quiet">{empty}</p> :
    <div className="scroll"><table><thead><tr><th>Operation</th><th>Target</th><th>Asked by</th><th>Status</th><th>Approvals</th><th>Asked</th></tr></thead>
      <tbody>{rows.map((r) => <tr key={r.id}>
        <td><Link href={`/request/?id=${r.id}`}>{catalog[r.type]?.title ?? r.type}</Link></td>
        <td>{Object.values(r.parameters).join(" · ")}<br /><span className="quiet">{r.account}</span></td>
        <td><Text>{r.requester}</Text></td><td><State r={r} /></td>
        <td className="num">{r.approvals} of {r.rule.approvals}</td><td className="num">{when(r.created_at)}</td></tr>)}</tbody></table></div>}</section>;
}

/** Shows only what is still missing before this person can approve something. */
function Setup() {
  const { account } = useAccount();
  const { data } = useApi<{ executors: Executor[] }>("/v1/catalog", 15_000);
  const { busy, run, note } = useAction();
  if (!data) return null;
  const online = data.executors.some((e) => e.online);
  const trusted = data.executors.some((e) => e.trusted_keys > 0);
  if (!online) return <div className="block"><h2 className="red">No executor is connected</h2><p>Nothing can be requested or run until one connects. This is safe: a missing executor blocks everything.</p></div>;
  if (!account.approval_keys.length && account.me.groups.length) return <div className="block"><h2>Create your approval passkey</h2>
    <p>Approvals happen on a separate page with a separate passkey. Your phone is the best place for it.</p>
    <div className="row"><Link className="button main" href="/phone/">Set up my phone</Link><button disabled={busy} onClick={() => run(async () => { location.href = (await api<{ link: string }>("POST", "/v1/me/approval-link", {})).link; })}>Use this device</button></div>{note}</div>;
  if (!trusted && account.approval_keys[0]) return <div className="block"><h2>The executor does not trust any approver yet</h2>
    <p>The person who runs the executor must accept your key. Compare this with the fingerprint your approval page showed, then run the trust command from the README. This notice clears within a minute.</p>
    <div className="code">{account.approval_keys[0].fingerprint}</div></div>;
  return null;
}
