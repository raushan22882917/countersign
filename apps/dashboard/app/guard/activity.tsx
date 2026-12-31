"use client";
import { summary, words, type Entry } from "../events";
import { Loading, Text, useApi, when } from "../lib";

/** Everything the evidence log holds about one agent, newest first. */
export function Activity({ id }: { id: string }) {
  const { data, error } = useApi<{ events: Entry[]; names: Record<string, string> }>(`/v1/agents/${encodeURIComponent(id)}/activity`, 10_000);
  if (!data) return <Loading error={error} />;
  if (!data.events.length) return <p className="quiet">Nothing yet.</p>;
  return <div className="scroll"><table className="stack"><thead><tr><th>Time</th><th>What happened</th><th>Details</th></tr></thead><tbody>{data.events.map((e) => <tr key={e.seq}><td className="num">{when(e.at)}</td><td className="nowrap"><strong>{words[e.type] ?? e.type}</strong></td><td className="full"><Text>{summary(e, data.names)}</Text></td></tr>)}</tbody></table></div>;
}
