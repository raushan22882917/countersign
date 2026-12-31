"use client";
import Link from "next/link";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { signWithPasskey } from "@countersign/web/passkey";
import { api, useAction } from "../lib";
import { Mark } from "./mark";
import { Padlock } from "./lock";
import "./welcome.css";

/** Words on one side, the lock on the other. A used passkey turns the second key. */
export function Access({ signed, children }: { signed: boolean; children: ReactNode }) {
  return <div className="ink access"><div className="pane"><Link className="name" href="/welcome/"><Mark />Worlo</Link><main>{children}</main></div>
    <div className="art"><Padlock bright follow from={{ turn: -.9 }} to={{ turn: signed ? -.3 : -.5, first: 1, second: signed ? 1 : .34, open: signed ? 1 : 0 }} /></div></div>;
}

/** Lets the lock open before the page changes, unless motion is turned off. */
export function useSigned() {
  const [signed, set] = useState(false);
  const finish = useCallback(async () => { set(true); if (!matchMedia("(prefers-reduced-motion: reduce)").matches) await new Promise((r) => setTimeout(r, 1300)); }, []);
  return { signed, finish };
}
export function usePasskeys() {
  const [ok, set] = useState(true);
  useEffect(() => set(!!window.PublicKeyCredential), []);
  return ok;
}
export const NoPasskeys = () => <p className="problem" role="alert">This browser cannot use passkeys. Open this page in a current version of Safari, Chrome, Edge or Firefox.</p>;

export function SignIn({ ended = false, onDone }: { ended?: boolean; onDone: () => void | Promise<void> }) {
  const { signed, finish } = useSigned(), { busy, run, note } = useAction(), able = usePasskeys();
  return <Access signed={signed}>
    <h1>{signed ? "Signed in" : ended ? "Sign in to continue" : "Sign in"}</h1>
    <p>{signed ? "Opening your dashboard" : "Use your fingerprint, face or device PIN. There is no password to type or steal."}</p>
    {able ? <button className="go" disabled={busy || signed} onClick={() => run(async () => {
      const o = await api<{ nonce: string }>("POST", "/v1/auth/options", { Purpose: "signin", Invite: "" });
      await api("POST", "/v1/auth/signin", { nonce: o.nonce, assertion: await signWithPasskey(location.hostname, "signin", o.nonce) });
      await finish(); await onDone();
    })}>{signed ? "Signed in" : busy ? "Waiting for your passkey" : "Sign in with passkey"}</button> : <NoPasskeys />}
    {note}
    <div className="help">
      <details><summary>First time here</summary><p>You need an invitation link from your administrator. It works once, for 24 hours, and creates your passkey.</p></details>
      <details><summary>My passkey is on another device</summary><p>Choose the option to use a phone or another device in the prompt, then scan the code it shows.</p></details>
      <details><summary>I lost the device with my passkey</summary><p>Ask whoever runs your server for a new sign-in link. After signing in, turn off the lost passkey under Signed-in devices.</p></details>
    </div>
    <p className="small">You are signed out after 2 hours without use, and after 12 hours in any case.</p>
  </Access>;
}
