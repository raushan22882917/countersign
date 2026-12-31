"use client";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";
import { Loading, Search, Tabs, api, useAction, useApi, useSettled, type Req } from "../lib";
import { RequestTable, Waiting } from "../list";

export default function Page() { return <Suspense fallback={<Loading />}><Requests /></Suspense>; }

type Filter = "" | "open" | "succeeded" | "stopped";
const filters: [Filter, string][] = [["", "All"], ["open", "Waiting"], ["succeeded", "Done"], ["stopped", "Not done"]];
interface Result { requests: Req[]; more: boolean }

function Requests() {
  const from = useSearchParams(), router = useRouter();
  const [state, setState] = useState<Filter>(filters.find(([k]) => k === from.get("state"))?.[0] ?? "");
  const [text, setText] = useState(from.get("q") ?? "");
  const q = useSettled(text.trim());
  const query = new URLSearchParams({ ...(state && { state }), ...(q && { q }) }).toString();
  const path = `/v1/requests?limit=25&${query}`;
  // Kept in the address, so Back returns to the same list.
  useEffect(() => { router.replace(`/requests/${query && `?${query}`}`, { scroll: false }); }, [query, router]);
  const { data, error } = useApi<Result>(path, 5000);
  const [older, setOlder] = useState<Result & { path: string }>();
  const { busy, run, note } = useAction();
  const extra = older?.path === path ? older : undefined;
  const first = data?.requests ?? [], seen = new Set(first.map((r) => r.id));
  const rows = [...first, ...(extra?.requests ?? []).filter((r) => !seen.has(r.id))];
  return <>
    <div className="head"><h1>Requests</h1><Link className="button main" href="/new/">New request</Link></div>
    <Waiting />
    <div className="tools"><Tabs label="Status" options={filters} value={state} set={setState} /><Search label="Search requests" value={text} set={setText} /></div>
    {!data ? <Loading error={error} /> : !rows.length
      ? <div className="block"><h2>{q || state ? "Nothing matches" : "No requests yet"}</h2><p>{q || state ? "Try another word or status." : "When a person or AI agent asks to do something risky, it appears here."}</p>
        {(q || state) && <button onClick={() => { setText(""); setState(""); }}>Clear</button>}</div>
      : <><RequestTable rows={rows} />{(extra ?? data).more && <button disabled={busy} onClick={() => run(async () => {
        const o = await api<Result>("GET", `${path}&before=${rows.at(-1)!.id}`);
        setOlder({ path, more: o.more, requests: [...rows, ...o.requests] });
      })}>{busy ? "Loading…" : "Show older"}</button>}{note}</>}
  </>;
}
