"use client";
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
    <p>Approve or deny requests from your phone, using your fingerprint or face. The app installs from the browser, so there is no app store to go through.</p>
    <div className="block"><h2>{keys.length ? "Add another phone" : "Set up your phone"}</h2>
      {!link ? <><p>This makes a code for your phone. It works once, for 24 hours. Anyone who scans it can add an approval passkey in your name, so keep it private.</p>
        <button className="main" disabled={busy} onClick={() => run(async () => setLink((await api<{ link: string }>("POST", "/v1/me/approval-link", {})).link))}>Show code</button>{note}</>
        : <div className="split"><Code value={link} /><ol>
          <li>Scan this with your phone camera and open the link. Use Safari on iPhone or Chrome on Android.</li>
          <li>Tap <b>Create passkey</b>, then keep the fingerprint it shows for the last step.</li>
          <li>Add the app to your home screen. The phone shows how.</li>
          <li>Open the app from your home screen, sign in, and tap <b>Turn on notifications</b>.</li>
          <li>The person who runs the executor accepts your key. Until then it cannot approve anything.</li></ol></div>}
      {link && <div className="row"><button onClick={() => { setLink(""); reload(); }}>I have scanned it</button></div>}</div>
    <h2>Your approval keys</h2>
    {!keys.length ? <p className="quiet">None yet.</p> : <div className="scroll"><table><thead><tr><th>Fingerprint</th></tr></thead><tbody>
      {keys.map((k) => <tr key={k.credential_id}><td className="mono">{k.fingerprint}</td></tr>)}</tbody></table></div>}
    <p>Already set up on this phone? Open <a href={account.approver_url}>{account.approver_url.replace("https://", "")}</a> there. Passkeys that sync to your other devices work on all of them.</p>
  </>;
}
