"use client";
import Link from "next/link";
import { useState } from "react";
import { agents } from "../connect/items";
import { Command, Logo, Step, Steps } from "../connect/parts";
import { AgentCode } from "./code";
import { Download } from "./download";

export default function Agents() {
  const [code, setCode] = useState("");
  return <>
    <p><Link href="/connect/">All connections</Link></p>
    <div className="head"><h1>Connect all your AI agents</h1></div>
    <p>One command finds every AI agent on a computer and connects it. After that, they ask you before doing something risky.</p>
    <Steps>
      <Step title="Create a code"><AgentCode code={code} set={setCode} /></Step>
      <Step title="Run this on the computer"><Download args={`--code ${code || "CODE"}`} ready={!!code} />
        <p>Open Terminal, paste the command and press Return. It shows what it will change and asks first. Type <b>y</b> to continue, then restart your agents.</p></Step>
      <Step title="Check it"><Command>~/.countersign/bin/countersign check</Command><p>Every agent should say “ready”. If you set up this computer before, you can now turn off its old agent under <Link href="/people/">People and agents</Link>.</p></Step>
    </Steps>
    <details className="fold"><summary>Supported agents and technical details</summary><p>To only look without changing anything, add <code>--dry-run</code>. To undo everything, run <code>~/.countersign/bin/countersign remove</code>.</p>
    <div className="scroll"><table><thead><tr><th>Agent</th><th>Commands when the hook itself breaks</th><th>Extra step</th></tr></thead><tbody>
      {agents.map((a) => <tr key={a.id}><td><Link className="named" href={`/connect/${a.id}/`}><Logo names={a.logos} size={20} />{a.name}</Link></td><td>Are {a.breaks}</td><td>{a.extra ?? "None"}</td></tr>)}</tbody></table></div>
    </details>
    <p>This guides your agents, but it is not a wall. For full protection, keep your real keys off the computer where agents work.</p>
  </>;
}
