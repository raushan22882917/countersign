"use client";
import Link from "next/link";
import { Download } from "../agents/download";
import { Command, keysTool } from "../connect/parts";
import { Icon } from "../icons";
import { Loading, Text, useApi, when } from "../lib";
import { checks, older, type Computer, type Watch } from "./checks";

function One({ c, latest }: { c: Computer; latest: string }) {
  const mac = c.health?.system.startsWith("macOS");
  return <section className="block"><div className="head sub"><h2><Text>{c.name}</Text></h2><span className={c.online ? "green" : "amber"}>{c.online ? "On" : c.last_seen_at ? `Off since ${when(c.last_seen_at)}` : "Not heard from yet"}</span></div>
    {c.health ? <><p className="quiet">{c.health.system}{!c.online && ", as it last reported"}</p><ul className="checks">{checks.map(([k, name, why, where]) => { const a = c.health![k]; return <li key={k}>
      <span className={a === "on" ? "green" : a === "off" ? "red" : "quiet"}><Icon name={a === "on" ? "done" : a === "off" ? "warn" : "wait"} /></span><span><strong>{name}: {a === "on" ? "on" : a === "off" ? "off" : "could not tell"}</strong>{a === "off" && <span className="quiet">{why}{mac && ` Turn it on in System Settings, ${where}.`}</span>}</span></li>; })}</ul></>
      : older(c.version, "0.3.0") ? <p>Its Worlo program needs an update first, below.</p> : <p>It does not share its protection status. You can turn that on below.</p>}
    {c.version && older(c.version, latest) && <p className="amber">Version {c.version} is running. Version {latest} is ready.</p>}</section>;
}

export default function HealthPage() {
  const { data, error } = useApi<Watch>("/v1/watch", 15_000);
  const head = <><div className="head"><h1>Computers</h1></div><p>The computers that work with Worlo, and whether their basic protection is on. Each one reports this itself, so it is a reminder, not proof.</p></>;
  if (!data) return <>{head}<Loading error={error} /></>;
  const update = data.computers.some((c) => c.version && older(c.version, data.latest));
  return <>{head}
    {data.computers.length ? data.computers.map((c) => <One key={c.id} c={c} latest={data.latest} />) : <div className="block"><h2>No computer has joined yet</h2><p>A Mac or Linux computer reports here once it has joined.</p><Link className="button" href="/connect/computer/">Add a computer</Link></div>}
    {update && <section className="block"><h2>Update the program</h2><p>Run this on the computer. Its keys and connections stay as they are.</p><Download program="worlo-keys" run="install" ready /></section>}
    <details className="block fold"><summary>Show a computer’s protection status here</summary><p>It is off until the person who uses the computer runs this on it. The first command shows what would be sent. The second starts sending it.</p>
      <Command>{`${keysTool} health`}</Command><Command>{`${keysTool} health on`}</Command>
      <p>It sends five things: the system’s version, and if disk encryption, the firewall, the screen lock and automatic updates are on. It never sends files, programs, places or what someone does. <code>health off</code> stops it and clears what is shown here.</p></details>
    <p className="quiet">Phones and browsers cannot report this. See who is signed in, and from where, under <Link href="/devices/">Signed-in devices</Link>.</p>
  </>;
}
