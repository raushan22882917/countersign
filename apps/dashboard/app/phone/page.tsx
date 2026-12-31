"use client";
import Link from "next/link";
import { useMemo, useState } from "react";
import { encode } from "uqr";
import { api, useAction } from "../lib";
import { useAccount } from "../shell";

function Code({ value }: { value: string }) {
  const { size, path } = useMemo(() => {
    const { size, data } = encode(value, { border: 4 });
    return { size, path: data.flatMap((row, y) => row.map((on, x) => on ? `M${x} ${y}h1v1h-1z` : "")).join("") };
  }, [value]);
  return <svg className="qr" viewBox={`0 0 ${size} ${size}`} role="img" aria-label="Code to scan with your phone camera" shapeRendering="crispEdges"><path d={`M0 0h${size}v${size}H0z`} fill="#fff" /><path d={path} fill="#000" /></svg>;
}

export default function Phone() {
  const { account, reload } = useAccount();
  const { busy, run, note } = useAction();
  const [link, setLink] = useState("");
  const keys = account.approval_keys;
  return <>
    <div className="head"><h1>Phone app</h1></div>
    <p>Say yes or no to requests from your phone, with your fingerprint or face. Administrators can also follow requests, alerts, agents, computers and the full history there. No app store needed.</p>
    <div className="block"><h2>{keys.length ? "Add another phone" : "Set up your phone"}</h2>
      {!link ? <><p>Show a code, then scan it with your phone. Keep it private: whoever scans it could approve as you. It works once, for 24 hours.</p>
        <button className="main" disabled={busy} onClick={() => run(async () => setLink((await api<{ link: string }>("POST", "/v1/me/approval-link", {})).link))}>Show code</button>{note}</>
        : <div className="split"><Code value={link} /><ol>
          <li>Scan this with your phone camera and open the link. Use Safari on iPhone or Chrome on Android.</li>
          <li>Tap <b>Create passkey</b>. The phone shows a long code. Keep it for the last step.</li>
          <li>Add the app to your home screen. The phone shows how.</li>
          <li>Open the app from your home screen, sign in, and tap <b>Turn on notifications</b>.</li>
          <li><Link href="/connect/approvers/">Tell your computer to trust this phone</Link>. Until then it cannot approve anything.</li></ol></div>}
      {link && <div className="row"><button onClick={() => { setLink(""); reload(); }}>I have scanned it</button></div>}</div>
    {keys.length > 0 && <details className="fold"><summary>Technical details</summary><div className="scroll"><table><thead><tr><th>Your phone’s code (fingerprint)</th></tr></thead><tbody>
      {keys.map((k) => <tr key={k.credential_id}><td className="mono">{k.fingerprint}</td></tr>)}</tbody></table></div></details>}
    <p>Already set up on this phone? Open <a href={account.approver_url}>{account.approver_url.replace("https://", "")}</a> there.</p>
  </>;
}
