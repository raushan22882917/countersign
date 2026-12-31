import Link from "next/link";
import type { ReactNode } from "react";
import { Mark } from "./mark";
import "./welcome.css";

export const Foot = () => <footer><div className="wide"><span className="name"><Mark />Worlo</span>
  <nav aria-label="About Worlo"><Link href="/security/">Security</Link><Link href="/privacy/">Privacy</Link><Link href="/status/">Status</Link></nav><span>Logos belong to their owners and show only what can be connected.</span></div></footer>;

/** A page of plain text that anyone can read. */
export function Doc({ title, lead, children }: { title: string; lead: string; children: ReactNode }) {
  return <div className="ink"><a className="skip" href="#main">Skip to the page</a>
    <div className="top"><header className="wide"><Link className="name" href="/welcome/"><Mark />Worlo</Link><nav aria-label="Main"><Link href="/security/">Security</Link><Link href="/privacy/">Privacy</Link><Link href="/status/">Status</Link></nav><Link className="enter" href="/signin/">Sign in</Link></header></div>
    <div className="doc"><main id="main"><h1>{title}</h1><p className="lead">{lead}</p>{children}</main></div><Foot /></div>;
}
