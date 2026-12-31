"use client";
import { useRouter } from "next/navigation";
import { useEffect, useMemo, useRef, useState } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { agents } from "./connect/items";
import { Icon } from "./icons";
import { api, useSettled, type Req } from "./lib";
import type { Page } from "./shell";
import { SystemLogo } from "./system";

interface Hit { href: string; label: string; note: string; provider?: string }
// Other words people may type for a page.
const also: Record<string, string> = { "/": "overview dashboard", "/connect/": "setup systems apps integrations", "/guard/": "freeze stop renew bots limits", "/watch/": "security", "/incidents/": "incidents problems emergency stop", "/systems/": "operations", "/policy/": "policy", "/evidence/": "evidence log audit", "/keys/": "tokens", "/devices/": "devices passkeys sessions sign out", "/health/": "device health", "/people/": "team users groups" };

/** Jumps to a page, a guide or a request. Opens with ⌘K or Ctrl K. */
export function Finder({ groups, close }: { groups: [string, Page[]][]; close: () => void }) {
  const router = useRouter(), ref = useRef<HTMLDialogElement>(null);
  const [q, setQ] = useState(""), [at, setAt] = useState(0), [found, setFound] = useState<Req[]>([]);
  const settled = useSettled(q.trim(), 200);
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); return () => d.close(); }, []);
  useEffect(() => {
    if (settled.length < 2) { setFound([]); return; }
    const c = new AbortController();
    api<{ requests: Req[] }>("GET", `/v1/requests?limit=5&q=${encodeURIComponent(settled)}`, undefined, c.signal).then((o) => setFound(o.requests), () => {});
    return () => c.abort();
  }, [settled]);
  const hits = useMemo<Hit[]>(() => {
    const words = q.toLowerCase().trim();
    const fixed: Hit[] = [
      ...groups.flatMap(([, ps]) => ps.map((p) => ({ href: p.href, label: p.label, note: "Page" }))),
      { href: "/new/", label: "New request", note: "Page" },
      ...Object.entries(providers).filter(([id]) => id !== "sandbox").map(([id, name]) => ({ href: `/connect/${id}/`, label: name, note: "Guide", provider: id })),
      ...agents.map((a) => ({ href: `/connect/${a.id}/`, label: a.name, note: "Guide" })),
    ];
    return [...(words ? fixed.filter((h) => `${h.label} ${h.note === "Page" ? also[h.href] ?? "" : ""}`.toLowerCase().includes(words)).slice(0, 8) : fixed.slice(0, 9)),
      ...(words ? found.map((r) => ({ href: `/request/?id=${r.id}`, label: `${catalog[r.type]?.title ?? r.type}: ${Object.values(r.parameters).join(" · ")}`, note: "Request", provider: catalog[r.type]?.provider })) : [])];
  }, [q, found, groups]);
  useEffect(() => setAt(0), [q]);
  const go = (h?: Hit) => { if (h) { close(); router.push(h.href); } };
  const now = Math.min(at, Math.max(0, hits.length - 1));
  return <dialog ref={ref} className="finder" aria-label="Search" onCancel={(e) => { e.preventDefault(); close(); }} onClick={(e) => { if (e.target === ref.current) close(); }}>
    <div className="inside"><label className="search"><span className="hidden">Search pages, guides and requests</span><Icon name="search" />
      <input autoFocus value={q} placeholder="What are you looking for?" maxLength={100} role="combobox" aria-expanded="true" aria-controls="hits" aria-activedescendant={hits.length ? `hit-${now}` : undefined} autoComplete="off" spellCheck={false} onChange={(e) => setQ(e.target.value)}
        onKeyDown={(e) => { if (e.key === "ArrowDown") { e.preventDefault(); setAt((now + 1) % Math.max(1, hits.length)); } if (e.key === "ArrowUp") { e.preventDefault(); setAt((now - 1 + hits.length) % Math.max(1, hits.length)); } if (e.key === "Enter") go(hits[now]); }} /></label>
      <ul id="hits" role="listbox" aria-label="Results">{hits.map((h, i) => <li key={h.href + h.note} id={`hit-${i}`} role="option" aria-selected={i === now} onMouseMove={() => setAt(i)} onClick={() => go(h)}>
        <span className="named">{h.provider && <SystemLogo id={h.provider} size={18} />}<span>{h.label}</span></span><span className="quiet">{h.note}</span></li>)}</ul>
      {!hits.length && <p className="quiet">Nothing matches “{q}”.</p>}</div></dialog>;
}
