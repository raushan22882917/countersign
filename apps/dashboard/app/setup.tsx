"use client";
import Link from "next/link";
import { api, useAction } from "./lib";
import type { Status } from "./connect/parts";
import { useAccount } from "./shell";

/** Shows only what is still missing before this person can approve something. */
export function Setup({ data }: { data: Status }) {
  const { account } = useAccount();
  const { busy, run, note } = useAction();
  if (!data.executors.some((e) => e.online)) return <div className="block"><h2 className="red">Nothing can run right now</h2><p>The computer that does the work is off. This is safe: until it is back, everything stays blocked.</p></div>;
  if (!account.approval_keys.length && account.me.groups.length) return <div className="block"><h2>Set up your phone to approve</h2>
    <p>You say yes or no with your fingerprint or face. It takes about a minute.</p>
    <div className="row"><Link className="button main" href="/phone/">Set up my phone</Link><button disabled={busy} onClick={() => run(async () => { location.href = (await api<{ link: string }>("POST", "/v1/me/approval-link", {})).link; })}>Use this device instead</button></div>{note}</div>;
  if (!data.executors.some((e) => e.trusted_keys > 0) && account.approval_keys[0]) return <div className="block"><h2>One step left before you can approve</h2>
    <p>Your computer must first agree to trust your phone. It takes one command.</p>
    <div className="row"><Link className="button main" href="/connect/approvers/">Finish setting up</Link></div></div>;
  return null;
}
