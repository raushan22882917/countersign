"use client";
import Link from "next/link";
import { Ago, Countdown, State, Text, type Req } from "./lib";
import { useAccount } from "./shell";
import { Risk } from "./safety";
import { What } from "./system";

export const needs = (n: number) => n === 1 ? "1 request needs your answer" : `${n} requests need your answer`;

/** One small key for each approval an operation needs. Given ones are filled. */
export function Keys({ given, need, size = 18 }: { given: number; need: number; size?: number }) {
  return <span className="keys" role="img" aria-label={`${given} of ${need} approvals`}>{Array.from({ length: need }, (_, i) =>
    <svg key={i} data-given={i < given} width={size} height={size} viewBox="0 0 20 20" aria-hidden="true"><path d="M8.800 9.200H18v3.300h-2V11h-1.800v1.500h-2V11H8.800z" /><circle cx="6" cy="10" r="4" /><circle className="hole" cx="6" cy="10" r="1.300" /></svg>)}</span>;
}

/** Requests as rows that open the request. */
export function RequestTable({ rows }: { rows: Req[] }) {
  return <div className="scroll"><table className="requests"><thead><tr><th>What</th><th>Asked by</th><th>Status</th><th>When</th><th>Risk</th></tr></thead>
    <tbody>{rows.map((r) => <tr key={r.id}><td><Link href={`/request/?id=${r.id}`}><What r={r} /></Link></td>
      <td><Text>{r.requester}</Text></td><td><State r={r} /></td><td className="num"><Ago at={r.created_at} /></td><td><Risk type={r.type} /></td></tr>)}</tbody></table></div>;
}

/** The requests this person can decide on right now. */
export function Waiting({ bare = false }: { bare?: boolean }) {
  const { account, mine, open } = useAccount();
  if (!mine.length || !open) return null;
  const ready = account.approval_keys.length > 0;
  const rows = <ul className="rows">
    {mine.map((r) => <li key={r.id}><Link className="row-link" href={`/request/?id=${r.id}`}><What r={r} /></Link>
      <span className="quiet by">Asked by <Text>{r.requester}</Text> <Risk type={r.type} /></span>{r.decide_by && <span className="amber"><Countdown to={r.decide_by} now={open.now} /></span>}
      {ready ? <a className="button main" href={`${account.approver_url}/#${r.id}`} target="_blank" rel="noreferrer">Review</a> : <Link className="button" href="/phone/">Set up phone</Link>}</li>)}</ul>;
  return bare ? rows : <section className="block urgent"><h2>{needs(mine.length)}</h2>{rows}</section>;
}
