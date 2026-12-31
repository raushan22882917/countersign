"use client";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { SignIn } from "./welcome/access";
import { Mark } from "./welcome/mark";
import { Icon, type IconName } from "./icons";
import { Finder } from "./finder";
import { Notices, useNotices } from "./notices";
import { StopBanner, type Stop } from "./safety";
import { Dialog, api, confirmPasskey, onConfirmNeeded, useAction, useApi, type Account, type Req } from "./lib";

interface Shared { account: Account; reload: () => Promise<void>; open: { requests: Req[]; now: string; stop: Stop | null } | undefined; mine: Req[]; stop: Stop | null; refresh: () => Promise<void> }
const Ctx = createContext<Shared | null>(null);
export const useAccount = () => useContext(Ctx)!;

export interface Page { href: string; label: string; icon: IconName; also?: RegExp }
const more = "More";
export function pagesFor(a: Account): [string, Page[]][] {
  const watch = a.me.is_admin || a.me.groups.includes("security");
  const all: [string, (Page & { when?: boolean })[]][] = [
    ["", [{ href: "/", label: "Home", icon: "overview" }, { href: "/requests/", label: "Requests", icon: "requests", also: /^\/(new|request)\// }, { href: "/connect/", label: "Connect", icon: "connect", also: /^\/agents\// }, { href: "/phone/", label: "Phone app", icon: "phone", when: a.me.groups.length > 0 }]],
    ["Your team", [{ href: "/people/", label: "People and agents", icon: "people", also: /^\/person\//, when: a.me.is_admin }, { href: "/guard/", label: "Agent safety", icon: "stop", when: a.me.is_admin }]],
    ["Safety", [{ href: "/watch/", label: "Safety check", icon: "policy", when: watch }, { href: "/incidents/", label: "Alerts", icon: "incident", also: /^\/incident\//, when: watch }]],
    [more, [{ href: "/systems/", label: "Protected actions", icon: "operations", also: /^\/system\// }, { href: "/policy/", label: "Approval rules", icon: "rules", when: a.me.is_admin }, { href: "/evidence/", label: "History", icon: "evidence", when: a.me.is_admin }, { href: "/keys/", label: "Keys", icon: "key", when: a.me.is_admin }, { href: "/devices/", label: "Signed-in devices", icon: "devices" }, { href: "/health/", label: "Computers", icon: "computer", when: watch }, { href: "/subscriptions/", label: "Subscriptions", icon: "calendar", when: a.me.is_admin }, { href: "/settings/", label: "Settings", icon: "settings", when: a.me.is_admin }]],
  ];
  return all.map(([g, ps]) => [g, ps.filter((p) => p.when !== false)] as [string, Page[]]).filter(([, ps]) => ps.length);
}

export function Shell({ children }: { children: ReactNode }) {
  const path = usePathname();
  return path !== "/" && !/^\/(requests?|new|policy|devices|evidence|people|person|incidents?|settings|watch|keys|guard|subscriptions|health|systems?|connect|agents|phone)(\/|$)/.test(path) ? <>{children}</> : <Gate path={path}>{children}</Gate>;
}

function Gate({ path, children }: { path: string; children: ReactNode }) {
  const { data, error, load } = useApi<Account>("/v1/me", 60_000);
  useEffect(() => { addEventListener("signed-out", load); return () => removeEventListener("signed-out", load); }, [load]);
  if (error?.status === 401) return <SignIn ended={path !== "/"} onDone={load} />;
  if (!data) return <main className="narrow">{error ? <p className="error" role="alert">{error.message}</p> : <p className="quiet">Loading…</p>}</main>;
  return <Frame path={path} account={data} reload={load} offline={error?.status === 0}>{children}</Frame>;
}

function Frame({ path, account, reload, offline, children }: { path: string; account: Account; reload: () => Promise<void>; offline: boolean; children: ReactNode }) {
  const { data: open, load } = useApi<{ requests: Req[]; now: string; stop: Stop | null }>("/v1/requests?state=open", 5000);
  useEffect(() => { addEventListener("request-changed", load); return () => removeEventListener("request-changed", load); }, [load]);
  const { run, note } = useAction();
  const [menu, setMenu] = useState(false);
  const [finding, setFinding] = useState(false), [telling, setTelling] = useState(false), notices = useNotices(), stop = open?.stop ?? null;
  const closeNotices = useCallback(() => setTelling(false), []);
  const bell = <button className="plain bell" onClick={() => { setMenu(false); notices.load().finally(() => setTelling(true)); }}><Icon name="bell" size={20} /><span className="hidden">Notifications{notices.unread ? `, ${notices.unread} new` : ""}</span>{notices.unread > 0 && <i>{notices.unread > 9 ? "9+" : notices.unread}</i>}</button>;
  const closeFinder = useCallback(() => setFinding(false), []);
  const { me } = account;
  const mine = (open?.requests ?? []).filter((r) => r.state === "pending" && r.person_id !== me.id && !r.decided_by_me && r.rule.groups.some((g) => me.groups.includes(g)));
  useEffect(() => { setMenu(false); setFinding(false); }, [path]);
  useEffect(() => {
    const f = (e: KeyboardEvent) => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); setFinding((v) => !v); } if (e.key === "Escape") setMenu(false); };
    addEventListener("keydown", f); return () => removeEventListener("keydown", f);
  }, []);
  const groups = pagesFor(account);
  const here = groups.flatMap(([, p]) => p).find((p) => p.href === "/" ? path === "/" : path.startsWith(p.href) || p.also?.test(path));
  useEffect(() => { document.title = `${mine.length ? `(${mine.length}) ` : ""}${here?.label ?? "Worlo"} · Worlo`; }, [mine.length, here?.label]);
  return (
    <Ctx.Provider value={{ account, reload, open, mine, stop, refresh: async () => { await load(); await notices.load(); } }}>
      <a className="skip" href="#content">Skip to the page</a>
      <div className="shell">
        <header className="bar"><button className="plain" aria-expanded={menu} aria-controls="side" onClick={() => setMenu(!menu)}><Icon name={menu ? "close" : "menu"} size={22} /><span className="hidden">Menu</span></button>
          <strong className="brand"><Mark />Worlo</strong>
          <span className="row">{bell}<button className="plain" onClick={() => setFinding(true)}><Icon name="search" size={20} /><span className="hidden">Search</span></button></span></header>
        <aside className="side" id="side" data-open={menu}><div className="top-line"><strong className="brand"><Mark /><span>Worlo{account.company && <small>{account.company}</small>}</span></strong>{bell}</div>
          <button className="find" onClick={() => setFinding(true)}><Icon name="search" size={16} />Search<kbd>⌘K</kbd></button>
          <nav aria-label="Main">{groups.map(([g, ps]) => { const links = ps.map((p) => <Link key={p.href} href={p.href} aria-current={p === here ? "page" : undefined}><Icon name={p.icon} />{p.label}
              {p.href === "/requests/" && mine.length > 0 && <span className="count" aria-label={`${mine.length} waiting for you`}>{mine.length}</span>}</Link>);
            return g === more ? <details key={g} className="more" open={ps.includes(here!) || undefined}><summary>{g}</summary><div className="group">{links}</div></details> : <div key={g} className="group">{g && <span className="label">{g}</span>}{links}</div>; })}</nav>
          <div className="who"><span>{me.name}</span><button className="link" onClick={() => run(async () => { await api("POST", "/v1/auth/signout", {}); await reload(); })}>Sign out</button>{note}</div>
        </aside>
        {menu && <div className="shade" onClick={() => setMenu(false)} />}
        <main className="page" id="content">{offline && <p className="banner" role="status"><Icon name="warn" />The server cannot be reached. This page shows what it last knew, and keeps trying.</p>}{stop && <StopBanner stop={stop} />}{children}</main>
      </div>
      {finding && <Finder groups={groups} close={closeFinder} />}
      {telling && <Notices data={notices.data} load={notices.load} close={closeNotices} />}
      <Confirm />
    </Ctx.Provider>);
}

/** Shown when the server wants a passkey before it changes who has access. */
function Confirm() {
  const waiting = useRef<{ ok: () => void; no: (e: Error) => void } | null>(null);
  const [show, setShow] = useState(false);
  const { busy, run, note } = useAction();
  useEffect(() => { onConfirmNeeded(() => new Promise((ok, no) => { waiting.current = { ok, no }; setShow(true); })); return () => onConfirmNeeded(undefined); }, []);
  if (!show) return null;
  return <Dialog title="Confirm it is you" onClose={() => { setShow(false); waiting.current?.no(new Error("Not confirmed, so nothing was changed.")); }}>
    <p>This changes access or safety for the company, so it needs your passkey. You will not be asked again for 10 minutes.</p>
    <div className="row"><button className="main" autoFocus disabled={busy} onClick={() => run(async () => { await confirmPasskey(); setShow(false); waiting.current?.ok(); })}>{busy ? "Waiting for your passkey…" : "Use passkey"}</button>
      <button disabled={busy} onClick={() => { setShow(false); waiting.current?.no(new Error("Not confirmed, so nothing was changed.")); }}>Cancel</button></div>{note}
  </Dialog>;
}
