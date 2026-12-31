"use client";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { visible } from "@countersign/web/core";
import { signWithPasskey } from "@countersign/web/passkey";
import { Icon, type IconName } from "./icons";

export class ApiError extends Error { constructor(public status: number, message: string) { super(message); } }

/** Set by the page frame. It asks for a passkey, and rejects if the person closes it. */
let askToConfirm: (() => Promise<void>) | undefined;
export const onConfirmNeeded = (f: typeof askToConfirm) => { askToConfirm = f; };
export async function confirmPasskey() {
  const o = await call<{ nonce: string }>("POST", "/v1/auth/options", { Purpose: "signin", Invite: "" });
  await call("POST", "/v1/auth/confirm", { nonce: o.nonce, assertion: await signWithPasskey(location.hostname, "signin", o.nonce) });
}

/** Calls the server. Changing who has access asks for a passkey first, then carries on. */
export async function api<T>(method: "GET" | "POST", path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  try { return await call<T>(method, path, body, signal); }
  catch (e) {
    if (e instanceof ApiError && e.status === 401 && path !== "/v1/me") window.dispatchEvent(new Event("signed-out"));
    if (!(e instanceof ApiError) || e.status !== 428 || !askToConfirm) throw e;
    await askToConfirm();
    return call<T>(method, path, body, signal);
  }
}

async function call<T>(method: "GET" | "POST", path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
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
    const f = () => { if (!document.hidden) load(); };
    const t = setInterval(f, every);
    document.addEventListener("visibilitychange", f);
    return () => { clearInterval(t); document.removeEventListener("visibilitychange", f); };
  }, [load, every]);
  return { data, error, load };
}

/** Follows one request. The server answers the moment something changes. */
export function useRequest(id: string) {
  const [data, setData] = useState<Req>();
  const [error, setError] = useState<ApiError>();
  useEffect(() => {
    setData(undefined); setError(undefined);
    if (!id) return;
    const c = new AbortController(), pause = (ms: number) => new Promise((r) => setTimeout(r, ms));
    (async () => {
      let known = "";
      while (!c.signal.aborted) {
        if (document.hidden) { await pause(500); continue; }
        try {
          const r = await api<Req>("GET", `/v1/requests/${encodeURIComponent(id)}${known}`, undefined, c.signal);
          if (c.signal.aborted) return;
          setData(r); setError(undefined);
          if (known) window.dispatchEvent(new Event("request-changed"));
          if (!openStates.includes(r.state) && r.state !== "unknown") return;
          known = `?wait=20&state=${r.state}&approvals=${r.approvals}`;
        } catch (e) {
          if (c.signal.aborted) return;
          setError(e as ApiError);
          if ([403, 404].includes((e as ApiError).status)) return;
          await pause(3000);
        }
      }
    })();
    return () => c.abort();
  }, [id]);
  return { data, error };
}
export const openStates = ["preparing", "pending", "approved", "executing"];

/** The value once typing has stopped for a moment. */
export function useSettled<T>(value: T, ms = 300) {
  const [v, set] = useState(value);
  useEffect(() => { const t = setTimeout(() => set(value), ms); return () => clearTimeout(t); }, [value, ms]);
  return v;
}

export interface Me { id: string; name: string; groups: string[]; is_admin: boolean; person_id: string }
export interface Account { me: Me; approval_keys: { credential_id: string; public_key: string; fingerprint: string }[]; approver_url: string; company: string }
export interface Req {
  id: string; type: string; account: string; parameters: Record<string, string>; justification: string; state: string; detail: string;
  envelope: string | null; digest: string | null; rule: { approvals: number; groups: string[] }; policy_version: string; decide_by: string | null; created_at: string; updated_at: string;
  person_id: string; requester: string; requester_kind: string; person: string; approvals: number;
  decided_by_me: boolean; timeline?: { at: string; type: string; verdict: string; person_id: string }[];
  decisions?: { person_id: string; name: string; verdict: string; created_at: string }[]; receipt?: string | null; now?: string;
}
export interface Executor { id: string; name: string; own: boolean; slack: boolean; accounts: Record<string, string[]>; trusted_keys: number; trust_hash: string; version: string; last_seen_at: string | null; online: boolean }

const states: Record<string, [string, string, IconName]> = {
  preparing: ["Getting ready", "", "wait"], pending: ["Waiting for approval", "amber", "wait"], approved: ["Approved, starting", "amber", "wait"], executing: ["Running", "amber", "wait"],
  succeeded: ["Done", "green", "done"], failed: ["Did not run", "red", "stop"], unknown: ["Not sure it worked", "red", "warn"], denied: ["Denied", "red", "stop"], expired: ["No answer in time", "", "stop"], cancelled: ["Cancelled", "", "stop"],
};
export function State({ r }: { r: Pick<Req, "state" | "receipt"> }) {
  let [label, tone, icon] = states[r.state] ?? [r.state, "", "wait" as IconName];
  // "failed" with a receipt from the provider means it was attempted.
  if (r.state === "failed" && r.receipt && JSON.parse(r.receipt).state === "failed") label = "Failed";
  return <span className={`status ${tone}`}><Icon name={icon} size={16} />{label}</span>;
}
export const when = (s: string | null) => s ? new Date(s).toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }) : "Never";
/** "5 minutes ago", with the exact time on hover. */
export function Ago({ at }: { at: string | null }) {
  const [, tick] = useState(0);
  useEffect(() => { const t = setInterval(() => tick((n) => n + 1), 30_000); return () => clearInterval(t); }, []);
  if (!at) return <>Unknown</>;
  const s = Math.max(0, (Date.now() - Date.parse(at)) / 1000), f = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
  const text = s < 60 ? "Just now" : s < 3600 ? f.format(-Math.floor(s / 60), "minute") : s < 86400 ? f.format(-Math.floor(s / 3600), "hour") : s < 604800 ? f.format(-Math.floor(s / 86400), "day") : when(at);
  return <time dateTime={at} title={new Date(at).toLocaleString()}>{text[0]!.toUpperCase() + text.slice(1)}</time>;
}
export function Countdown({ to, now }: { to: string; now: string }) {
  const [left, setLeft] = useState<number>();
  useEffect(() => {
    const skew = Date.parse(now) - Date.now();
    const f = () => setLeft(Math.max(0, Math.floor((Date.parse(to) - Date.now() - skew) / 1000)));
    f(); const t = setInterval(f, 1000); return () => clearInterval(t);
  }, [to, now]);
  return left === undefined ? null : <span className="num">{Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")} left</span>;
}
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

/** A dialog that keeps focus inside, closes with Escape, and gives focus back. */
export function Dialog({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); return () => d.close(); }, []);
  return <dialog ref={ref} aria-labelledby="dialog-title" onCancel={(e) => { e.preventDefault(); onClose(); }} onClick={(e) => { if (e.target === ref.current) onClose(); }}>
    <div className="inside"><h2 id="dialog-title">{title}</h2>{children}</div></dialog>;
}

export function Search({ label, value, set }: { label: string; value: string; set: (v: string) => void }) {
  return <label className="search"><span className="hidden">{label}</span><Icon name="search" /><input type="search" value={value} placeholder={label} maxLength={100} onChange={(e) => set(e.target.value)} autoComplete="off" spellCheck={false} /></label>;
}
export function Tabs<T extends string>({ label, options, value, set }: { label: string; options: [T, string][]; value: T; set: (v: T) => void }) {
  return <div className="tabs" role="group" aria-label={label}>{options.map(([k, l]) => <button key={k} aria-pressed={k === value} onClick={() => set(k)}>{l}</button>)}</div>;
}
