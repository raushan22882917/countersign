"use client";
import { useEffect, useState } from "react";
import { Command, useHost } from "../connect/parts";

const systems = [["darwin-arm64", "Mac with Apple chip"], ["darwin-amd64", "Mac with Intel chip"], ["linux-amd64", "Linux, Intel or AMD"], ["linux-arm64", "Linux, ARM"]] as const;

/** The download and setup command for the chosen computer. */
export function Download({ args = "" }: { args?: string }) {
  const { origin } = useHost();
  const [system, setSystem] = useState<string>("darwin-arm64");
  const [sums, setSums] = useState<Record<string, string>>({});
  useEffect(() => {
    fetch("/downloads/SHA256SUMS").then((r) => r.ok ? r.text() : "").then((t) => setSums(Object.fromEntries(t.trim().split("\n").map((l) => l.trim().split(/\s+/).reverse() as [string, string])))).catch(() => {});
  }, []);
  const sum = sums[`countersign-${system}`];
  return <><label className="pick">Computer<select value={system} onChange={(e) => setSystem(e.target.value)}>{systems.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></label>
    <Command>{`curl -fsSLo countersign ${origin}/downloads/countersign-${system}\nchmod +x countersign\n./countersign setup --url ${origin}${args && " " + args}`}</Command>
    {sum && <p className="quiet">SHA-256 of this download: <span className="mono">{sum}</span></p>}</>;
}
