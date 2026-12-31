"use client";
import { useState } from "react";

export interface Day { day: string; done: number; stopped: number; total: number }

/** Requests a day for the chosen days: how many ran, and how many were stopped. */
export function Activity({ days, span }: { days: Day[]; span: number }) {
  const [on, setOn] = useState<number>();
  const all = Array.from({ length: span }, (_, i) => {
    const d = new Date(); d.setHours(12, 0, 0, 0); d.setDate(d.getDate() - span + 1 + i);
    const key = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    const x = days.find((y) => y.day === key);
    return { key, label: d.toLocaleDateString(undefined, { day: "numeric", month: "short" }), done: x?.done ?? 0, stopped: x?.stopped ?? 0 };
  });
  const most = Math.max(...all.map((d) => d.done + d.stopped));
  if (!most) return <p className="quiet">No request has finished in the last {span} days.</p>;
  const top = most <= 4 ? 4 : Math.ceil(most / 4) * 4;
  return <div className="activity">
    <p className="legend"><span><i className="s1" />Done</span><span><i className="s2" />Not done</span></p>
    <div className="plot" onMouseLeave={() => setOn(undefined)}>
      {[top, top / 2, 0].map((v) => <span key={v} className="line" style={{ bottom: `${(v / top) * 100}%` }}><span>{v}</span></span>)}
      <div className="bars" style={{ gridTemplateColumns: `repeat(${span}, 1fr)` }}>{all.map((d, i) => <button key={d.key} className="day" aria-label={`${d.label}: ${d.done} done, ${d.stopped} stopped or failed`} data-on={on === i} onMouseEnter={() => setOn(i)} onFocus={() => setOn(i)} onBlur={() => setOn(undefined)}>
        {d.stopped > 0 && <i className="s2" style={{ height: `${(d.stopped / top) * 100}%` }} />}{d.done > 0 && <i className="s1" style={{ height: `${(d.done / top) * 100}%` }} />}</button>)}</div>
      {on !== undefined && <div className="tip" style={{ left: `${((on + .5) / span) * 100}%`, transform: `translateX(${on < span / 5 ? "-10%" : on > span * .75 ? "-90%" : "-50%"})` }}><strong>{all[on]!.label}</strong><span>{all[on]!.done} done</span><span>{all[on]!.stopped} stopped or failed</span></div>}
    </div>
    <p className="axis"><span>{all[0]!.label}</span><span>{all[span - 1]!.label}</span></p>
    <details><summary>Show as a table</summary><table><thead><tr><th>Day</th><th>Done</th><th>Not done</th></tr></thead><tbody>{all.map((d) => <tr key={d.key}><td>{d.label}</td><td className="num">{d.done}</td><td className="num">{d.stopped}</td></tr>)}</tbody></table></details>
  </div>;
}
