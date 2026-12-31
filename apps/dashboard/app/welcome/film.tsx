"use client";
import { useEffect, useRef, useState } from "react";
import { Icon } from "../icons";
import { SystemLogo } from "../system";
import { Padlock } from "./lock";

const scenes = [
  ["Someone asks", "A person, or an AI agent like Claude Code, names one operation and one target. Asking is all they can do. They hold no key to the system."],
  ["The real target is read", "Before anyone is asked to decide, Worlo looks up the table itself. Approvers see its actual size and what depends on it, not what the request claims."],
  ["The first person signs", "The request opens on their phone. A fingerprint or face signs exactly what is on the screen, so changing one letter afterwards breaks the signature."],
  ["A second person signs", "What can’t be undone needs two people, and neither can be the one who asked. If nobody answers in five minutes, the request expires and nothing runs."],
  ["It runs once", "A separate program checks both signatures and reads the target again. If anything changed, it stops. Otherwise it runs that one operation, and keeps a signed receipt."],
] as const;
const strokes = [
  "M5 37C13 27 22 10 27 6c2 9 1 21 4 31M11 27c8-3 17-4 26-4m14 1c-5-2-9 1-8 4 1 4 7 3 6 7-1 3-7 3-9 1m14 1C60 27 66 12 63 7c-4 1-6 19-6 29 2-7 7-13 10-11 4 2-2 11 2 11 5 1 9-11 14-11 4 0 1 2-1 2-6-1-9 8-5 9 4 0 7-5 8-10-1 6-1 10 3 10 8 0 14-7 30-9",
  "M6 36C10 20 14 9 18 6c9-5 19 3 11 11-5 5-14 5-14 5 6 0 10 13 16 14m14-13c-5-2-10 3-9 8 1 6 8 3 10-5-1 5-1 10 2 10 4 0 6-6 8-12 0 5 1 12 4 12 4 0 5-7 6-12 1 3 4 1 7 0-2 5-4 12 0 12 8 0 16-6 30-9M75 14l1 1",
];

/** One request, start to finish. The words scroll and the order beside them is filled in. */
export function Film() {
  const [at, setAt] = useState(0), list = useRef<HTMLOListElement>(null);
  useEffect(() => {
    const small = matchMedia("(max-width: 900px)").matches;
    const seen = new IntersectionObserver((es) => es.forEach((e) => { if (e.isIntersecting) setAt(Number((e.target as HTMLElement).dataset.n)); }), { rootMargin: small ? "-72% 0px -27% 0px" : "-50% 0px -49% 0px" });
    list.current!.querySelectorAll("li").forEach((l) => seen.observe(l));
    return () => seen.disconnect();
  }, []);
  const sign = (n: 0 | 1, name: string) => <div className="sig" data-on={at >= n + 2} data-ink={n}><svg viewBox="0 0 130 44" aria-hidden="true"><path pathLength="1" d={strokes[n]} /></svg><span>{name}</span><em>{at >= n + 2 ? "Signed with a passkey" : "Not signed"}</em></div>;
  return <section className="film" id="how"><div className="wide"><h2 className="hidden">How it works</h2>
    <ol ref={list}>{scenes.map(([t, d], i) => <li key={t} data-n={i} data-on={at === i}><h3>{t}</h3><p>{d}</p></li>)}</ol>
    <div className="stage" data-at={at} aria-hidden="true">
      <Padlock from={{ turn: -.5 }} to={{ first: at >= 2 ? 1 : 0, second: at >= 3 ? 1 : 0, open: at >= 4 ? 1 : 0, turn: -.5 + at * .06 }} />
      <div className="slip"><header><SystemLogo id="postgres" size={24} /><div><strong>Delete a PostgreSQL table</strong><span>Example request from Claude Code</span></div></header>
        <dl><div><dt>Table</dt><dd>public.orders_old</dd></div>
          <div className="fact" data-on={at >= 1}><dt>Size</dt><dd>2.4 GB</dd></div><div className="fact" data-on={at >= 1}><dt>Tables that point to it</dt><dd>none</dd></div><div className="fact" data-on={at >= 1}><dt>Views that use it</dt><dd>none</dd></div></dl>
        <div className="signs">{sign(0, "Asha Rao")}{sign(1, "Ravi Menon")}</div>
        <p className="end" data-on={at >= 4}><Icon name="done" size={18} />Ran once. Receipt signed.</p></div>
    </div></div></section>;
}
