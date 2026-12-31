"use client";
import Link from "next/link";
import { useEffect, useState } from "react";
import { createPasskey } from "@countersign/web/passkey";
import { api, useAction } from "../lib";
import { Access, NoPasskeys, usePasskeys, useSigned } from "../welcome/access";

export default function Enrol() {
  const [invite, setInvite] = useState<string>();
  const { signed, finish } = useSigned(), { busy, run, note } = useAction(), able = usePasskeys();
  useEffect(() => setInvite(location.hash.slice(1)), []);
  if (invite !== undefined && !invite.startsWith("inv_")) return <Access signed={false}><h1>This link is incomplete</h1><p>Open the whole link you were sent. If it still does not work, ask your administrator for a new one.</p><Link className="see" href="/signin/">I already have a passkey</Link></Access>;
  return <Access signed={signed}>
    <h1>{signed ? "Passkey created" : "Create your passkey"}</h1>
    <p>{signed ? "Opening your dashboard" : "You have been invited to Worlo. A passkey replaces a password: it stays with your device, and only your fingerprint, face or PIN can use it."}</p>
    {able ? <button className="go" disabled={busy || signed || !invite} onClick={() => run(async () => {
      const o = await api<{ nonce: string; person: string; name: string }>("POST", "/v1/auth/options", { Purpose: "enrol", Invite: invite });
      const k = await createPasskey({ rpId: location.hostname, rpName: "Worlo", person: o.person, name: o.name, site: "dashboard", nonce: o.nonce });
      await api("POST", "/v1/auth/enrol", { nonce: o.nonce, invite, ...k });
      await finish(); location.replace("/");
    })}>{signed ? "Passkey created" : busy ? "Waiting for your device" : "Create passkey"}</button> : <NoPasskeys />}
    {note}
    <ol className="path"><li aria-current={!signed || undefined}><strong>Create your passkey</strong><span>On this device, now</span></li><li><strong>Set up your phone</strong><span>If you will approve requests</span></li><li><strong>Approve or ask</strong><span>From your dashboard</span></li></ol>
    <p className="small">This link works once. <Link href="/signin/">I already have a passkey</Link></p>
  </Access>;
}
