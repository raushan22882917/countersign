"use client";
import { useMemo, useState } from "react";
import { catalog, providers } from "@countersign/web/catalog";
import { Icon } from "../icons";
import { sets } from "../sets";
import { SystemLogo } from "../system";

const systems = Object.keys(providers).filter((p) => p !== "sandbox");
const all = Object.values(catalog).filter((o) => o.provider !== "sandbox");
/** Pick a system and read exactly what is guarded there. It comes from the same list the product runs on. */
export function Covers() {
  const [picked, setPicked] = useState("github"), [find, setFind] = useState("");
  const shown = useMemo(() => {
    const words = find.toLowerCase().split(/\s+/).filter(Boolean);
    return sets.map(([name, ids]) => [name, ids.filter((id) => { const text = `${providers[id]} ${name} ${all.filter((o) => o.provider === id).map((o) => o.title + " " + o.effect).join(" ")}`.toLowerCase(); return words.every((w) => text.includes(w)); })] as const).filter(([, ids]) => ids.length);
  }, [find]);
  const ids = shown.flatMap(([, s]) => s), on = ids.includes(picked) ? picked : ids[0];
  const list = all.filter((o) => o.provider === on);
  return <section className="covers" id="covers"><div className="wide">
    <div className="intro"><h2>{all.length} operations across {systems.length} systems</h2><p>Each one is written out in advance, with its exact effect. Anything not on the list cannot be asked for at all.</p></div>
    <div className="explore"><div>
      <label className="find-system"><Icon name="search" size={18} /><span className="hidden">Search systems and operations</span><input type="search" placeholder="Search, for example refund" value={find} onChange={(e) => setFind(e.target.value)} /></label>
      {ids.length ? <div className="sets">{shown.map(([name, s]) => <div className="set" key={name}><h3>{name}</h3><div className="grid">{s.map((id) => <button key={id} aria-pressed={on === id} onClick={() => setPicked(id)}><SystemLogo id={id} size={20} />{providers[id]}</button>)}</div></div>)}</div>
        : <p role="status">Nothing matches. That means Worlo cannot do it, not even with approval.</p>}</div>
      {on && <div className="order" aria-live="polite"><header><SystemLogo id={on} size={32} /><h3>{providers[on]}</h3></header>
        <ul>{list.map((o) => <li key={o.title}><div><strong>{o.title}</strong><span>{o.effect}</span><span className="takes">The request names: {o.parameters.map((p) => p.label.replace(/^([A-Z])(?=[a-z]+\b)/, (c) => c.toLowerCase())).join(", ")}</span></div><span className="marks" data-two={!o.reversible}><i /><i /><span>{o.reversible ? "One approval" : "Two approvals"}</span></span></li>)}</ul>
        <p className="note">Can be connected. Worlo reaches {providers[on]} only from your own computer, with a key you add there. Worlo’s server never gets it.</p></div>}
    </div></div></section>;
}
