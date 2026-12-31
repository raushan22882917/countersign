"use client";
import Link from "next/link";
import { agents } from "../connect/items";
import { Command, Logo, Step, Steps } from "../connect/parts";
import { Download } from "./download";

export default function Agents() {
  return <>
    <p><Link href="/connect/">All connections</Link></p>
    <div className="head"><h1>Connect every coding agent at once</h1></div>
    <p>One command connects every agent it finds on a computer. They then share one token, so locking it stops all of them. For a token each, use the separate guides.</p>
    <Steps>
      <Step title="Create a token"><p>Add an agent under <Link href="/people/">People and agents</Link> and copy its token. Its owner can never approve its requests, so choose someone other than the approver.</p></Step>
      <Step title="Run this on the computer"><Download />
        <p>It lists each file it will change and asks before changing anything. Add <code>--dry-run</code> to only look. Then restart your agents.</p></Step>
      <Step title="Check it"><Command>~/.countersign/bin/countersign check</Command><p>To undo everything, run <code>~/.countersign/bin/countersign remove</code>.</p></Step>
    </Steps>
    <h2>Supported agents</h2>
    <div className="scroll"><table><thead><tr><th>Agent</th><th>Commands when the hook itself breaks</th><th>Extra step</th></tr></thead><tbody>
      {agents.map((a) => <tr key={a.id}><td><Link className="named" href={`/connect/${a.id}/`}><Logo names={a.logos} size={20} />{a.name}</Link></td><td>Are {a.breaks}</td><td>{a.extra ?? "None"}</td></tr>)}</tbody></table></div>
    <p>Hooks guide an agent; they are not a wall. What protects a system is that no key for it is on the agent’s computer.</p>
  </>;
}
