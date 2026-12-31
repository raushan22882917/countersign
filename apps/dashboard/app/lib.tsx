"use client";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { visible } from "@countersign/web/core";

export class ApiError extends Error { constructor(public status: number, message: string) { super(message); } }

export async function api<T>(method: "GET" | "POST", path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, { method, signal, headers: body === undefined ? {} : { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) })
    .catch((e) => { if (signal?.aborted) throw e; throw new ApiError(0, "The server could not be reached."); });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, out.error ?? "The server could not answer.");
  return out as T;
}

/** Loads a path and refreshes it while the tab is visible. */
export function useApi<T>(path: string | null, every = 0) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<ApiError>();
  const run = useRef(0);
  const load = useCallback(async () => {
    if (!path) return;
    const n = ++run.current;
    try { const d = await api<T>("GET", path); if (n === run.current) { setData(d); setError(undefined); } }
    catch (e) { if (n === run.current) setError(e as ApiError); }
  }, [path]);
  useEffect(() => {
    load();
    if (!every) return;
    const t = setInterval(() => { if (!document.hidden) load(); }, every);
    return () => clearInterval(t);
  }, [load, every]);
  return { data, error, load };
}

export interface Me { id: string; name: string; groups: string[]; is_admin: boolean; person_id: string }
export interface Account { me: Me; approval_keys: { credential_id: string; public_key: string; fingerprint: string }[]; approver_url: string }
export interface Req {
  id: string; type: string; account: string; parameters: Record<string, string>; justification: string; state: string; detail: string;
  envelope: string | null; digest: string | null; rule: { approvals: number; groups: string[] }; policy_version: string; decide_by: string | null; created_at: string; updated_at: string;
  person_id: string; requester: string; requester_kind: string; person: string; approvals: number;
  decisions?: { name: string; verdict: string; created_at: string }[]; receipt?: string | null; now?: string;
}
export interface Executor { id: string; name: string; accounts: Record<string, string[]>; trusted_keys: number; trust_hash: string; version: string; last_seen_at: string | null; online: boolean }

const states: Record<string, [string, string]> = {
  preparing: ["Reading the target", ""], pending: ["Waiting for approval", "amber"], approved: ["Approved, starting", "amber"], executing: ["Running", "amber"],
  succeeded: ["Done", "green"], failed: ["Did not run", "red"], unknown: ["Result unknown", "red"], denied: ["Denied", "red"], expired: ["Expired", ""], cancelled: ["Cancelled", ""],
};
export function State({ r }: { r: Pick<Req, "state" | "receipt"> }) {
  let [label, tone] = states[r.state] ?? [r.state, ""];
  // "failed" with a receipt from the provider means it was attempted.
  if (r.state === "failed" && r.receipt && JSON.parse(r.receipt).state === "failed") label = "Failed";
  return <span className={`status ${tone}`}>{label}</span>;
}
export const when = (s: string | null) => s ? new Date(s).toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }) : "Never";
export const Text = ({ children }: { children: string }) => <>{visible(children)}</>;

export function Loading({ error }: { error?: ApiError }) {
  if (!error) return <p className="quiet">Loading…</p>;
  if (error.status === 403) return <p>You do not have access to this page. Ask an administrator.</p>;
  return <p className="error" role="alert">{error.message} This page keeps trying.</p>;
}

/** Runs an action, disables its button meanwhile, and shows what went wrong. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = async (f: () => Promise<void>) => {
    setBusy(true); setError("");
    try { await f(); } catch (e) { setError(e instanceof Error ? e.message : "Something went wrong."); } finally { setBusy(false); }
  };
  return { busy, run, note: error ? <p className="error" role="alert">{error}</p> : null };
}

export function Secret({ title, children, value }: { title: string; children: ReactNode; value: string }) {
  return <div className="block" role="status"><h2>{title}</h2><p>{children}</p><div className="code">{value}</div></div>;
}
