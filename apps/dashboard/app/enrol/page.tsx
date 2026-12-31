"use client";
import { useEffect, useState } from "react";
import { createPasskey } from "@countersign/web/passkey";
import { api, useAction } from "../lib";

export default function Enrol() {
  const [invite, setInvite] = useState<string>();
  const { busy, run, note } = useAction();
  useEffect(() => setInvite(location.hash.slice(1)), []);
  if (invite === undefined) return null;
  if (!invite.startsWith("inv_")) return <><h1>This link is incomplete</h1><p>Open the full link you were sent, or ask for a new one.</p></>;
  return <><h1>Create your sign-in passkey</h1><p>It replaces a password. Your device asks for your fingerprint, face or PIN.</p>
    <button className="main" disabled={busy} onClick={() => run(async () => {
      const o = await api<{ nonce: string; person: string; name: string }>("POST", "/v1/auth/options", { Purpose: "enrol", Invite: invite });
      const k = await createPasskey({ rpId: location.hostname, rpName: "Countersign", person: o.person, name: o.name, site: "dashboard", nonce: o.nonce });
      await api("POST", "/v1/auth/enrol", { nonce: o.nonce, invite, ...k });
      location.replace("/");
    })}>Create passkey</button>{note}</>;
}
