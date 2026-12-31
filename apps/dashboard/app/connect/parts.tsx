"use client";
import Link from "next/link";
import { useEffect, useState, type ReactNode } from "react";
import { useApi, type Executor } from "../lib";

export interface Status { executors: Executor[]; agents: { client: string; last_seen_at: string }[]; slack: boolean; approvers: number }
export const useStatus = () => useApi<Status>("/v1/catalog", 10_000);
export const accountsOf = (s: Status, provider: string) => [...new Set(s.executors.flatMap((e) => Object.keys(e.accounts)).filter((a) => a.startsWith(provider + ":")))];

export function Logo({ names, size = 28 }: { names: string[]; size?: number }) {
  return <span className="logos" aria-hidden="true">{names.map((n) => <img key={n} src={`/logos/${n}.svg`} alt="" width={size} height={size} />)}</span>;
}

export function Command({ children, ready = true }: { children: string; ready?: boolean }) {
  const [label, setLabel] = useState("Copy");
  return <div className="command"><pre className="code">{children}</pre><button disabled={!ready} onClick={async () => {
    await navigator.clipboard.writeText(children).then(() => setLabel("Copied"), () => setLabel("Select and copy"));
    setTimeout(() => setLabel("Copy"), 2000);
  }}>{label}</button></div>;
}

/** The page's own address, and the server's address for ssh. */
export function useHost() {
  const [h, set] = useState({ origin: "", ssh: "SERVER" });
  useEffect(() => {
    const ip = /(?:^|\.)(\d+-\d+-\d+-\d+)\.sslip\.io$/.exec(location.hostname);
    set({ origin: location.origin, ssh: ip ? ip[1]!.replaceAll("-", ".") : location.hostname });
  }, []);
  return h;
}

export function Steps({ children }: { children: ReactNode }) { return <ol className="steps">{children}</ol>; }
export function Step({ title, children }: { title: string; children: ReactNode }) { return <li><h2>{title}</h2>{children}</li>; }

/** A value typed into the page that completes a command. Checked, because it ends up in a shell. */
export function Field({ label, example, pattern, bad, value, set }: { label: string; example: string; pattern: RegExp; bad: string; value: string; set: (v: string) => void }) {
  const wrong = value !== "" && !pattern.test(value);
  return <label className="field">{label}<input value={value} placeholder={example} spellCheck={false} autoCapitalize="off" autoComplete="off" aria-invalid={wrong} onChange={(e) => set(e.target.value.trim())} />
    {wrong && <span className="error">{bad}</span>}</label>;
}

export function Problems({ rows }: { rows: [string, ReactNode][] }) {
  return <><h2>If something goes wrong</h2><div className="scroll"><table><thead><tr><th>What you see</th><th>What to do</th></tr></thead><tbody>
    {rows.map(([a, b]) => <tr key={a}><td>{a}</td><td>{b}</td></tr>)}</tbody></table></div></>;
}

export function Top({ name, logos, status, children }: { name: string; logos: string[]; status: ReactNode; children: ReactNode }) {
  return <><p><Link href="/connect/">All connections</Link></p>
    <div className="head guide"><Logo names={logos} size={40} /><div><h1>{name}</h1>{status}</div></div>{children}</>;
}

export function Connected({ s, provider }: { s: Status; provider: string }) {
  const { ssh } = useHost();
  const list = accountsOf(s, provider);
  if (!list.length) return null;
  return <div className="block"><h2>Connected now</h2><p>To disconnect one, run its command and then delete its key at the provider.</p>
    {list.map((a) => <div key={a}><p className="mono">{a}</p><Command>{`ssh -t root@${ssh} /opt/countersign/connect.sh remove ${a}`}</Command></div>)}</div>;
}
