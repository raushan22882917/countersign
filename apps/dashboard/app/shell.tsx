"use client";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { createContext, useContext, type ReactNode } from "react";
import { signWithPasskey } from "@countersign/web/passkey";
import { api, useAction, useApi, type Account } from "./lib";

const Ctx = createContext<{ account: Account; reload: () => Promise<void> } | null>(null);
export const useAccount = () => useContext(Ctx)!;

export function Shell({ children }: { children: ReactNode }) {
  const path = usePathname();
  return path.startsWith("/enrol") ? <main className="narrow">{children}</main> : <Gate path={path}>{children}</Gate>;
}

function Gate({ path, children }: { path: string; children: ReactNode }) {
  const { data, error, load } = useApi<Account>("/v1/me", 60_000);
  const { busy, run, note } = useAction();
  if (error?.status === 401) return (
    <main className="narrow"><h1>Sign in to Countersign</h1><p className="quiet">Use the passkey you created on this device.</p>
      <button className="main" disabled={busy} onClick={() => run(async () => {
        const o = await api<{ nonce: string }>("POST", "/v1/auth/options", { Purpose: "signin", Invite: "" });
        await api("POST", "/v1/auth/signin", { nonce: o.nonce, assertion: await signWithPasskey(location.hostname, "signin", o.nonce) });
        await load();
      })}>Sign in with passkey</button>{note}</main>);
  if (!data) return <main className="narrow">{error ? <p className="error" role="alert">{error.message}</p> : <p className="quiet">Loading…</p>}</main>;
  const links = [["/", "Requests"], ["/connect/", "Connect"], ...(data.me.groups.length ? [["/phone/", "Phone app"]] : []), ...(data.me.is_admin ? [["/people/", "People and agents"], ["/evidence/", "Evidence"]] : [])];
  return (
    <Ctx.Provider value={{ account: data, reload: load }}>
      <div className="shell">
        <aside className="side"><strong>Countersign</strong>
          <nav aria-label="Main">{links.map(([h, l]) => <Link key={h} href={h!} aria-current={path === h || (h === "/" && /^\/(new|request)/.test(path)) || (h === "/connect/" && /^\/(connect|systems|agents)/.test(path)) ? "page" : undefined}>{l}</Link>)}</nav>
          <div className="who">{data.me.name}<br /><button className="link" style={{ padding: 0 }} onClick={() => run(async () => { await api("POST", "/v1/auth/signout", {}); await load(); })}>Sign out</button></div>
        </aside>
        <main className="page">{children}</main>
      </div>
    </Ctx.Provider>);
}
