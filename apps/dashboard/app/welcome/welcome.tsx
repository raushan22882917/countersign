"use client";
import Link from "next/link";
import { useEffect, useState } from "react";
import { agents } from "../connect/items";
import { Logo } from "../connect/parts";
import { Mark } from "./mark";
import { Covers } from "./covers";
import { Film } from "./film";
import { Foot } from "./frame";
import { Padlock } from "./lock";
import "./welcome.css";

const cases: [string, string][] = [
  ["Nobody answers", "The request expires after five minutes. Nothing runs, and nobody is locked out."],
  ["The target changes after approval", "It is read again just before running. If a detail differs, the operation stops."],
  ["Someone approves their own request", "Refused. The same goes for a request from an AI agent they own."],
  ["This website is taken over", "It still cannot approve anything. The program that runs operations checks every signature itself, against keys it was given separately."],
  ["The same approval is used twice", "Refused. Each approval works for one operation, one time."],
  ["A request looks suspicious", "Deny and report it. That locks whoever asked until two administrators agree to unlock them."],
];

export function Welcome() {
  const [small, setSmall] = useState<boolean>(), [menu, setMenu] = useState(false);
  useEffect(() => { const m = matchMedia("(max-width: 900px)"), f = () => setSmall(m.matches); f(); m.addEventListener("change", f); return () => m.removeEventListener("change", f); }, []);
  const place = small ? { turn: -.42, scale: 1.02 } : { turn: -.52, scale: 1 };
  return <div className="ink">
    <a className="skip" href="#main">Skip to the page</a>
    <div className="top"><header className="wide"><Link className="name" href="/welcome/"><Mark />Worlo</Link>
      <nav aria-label="Main" data-open={menu} id="menu" onClick={() => setMenu(false)}><a href="#how">How it works</a><a href="#covers">What it covers</a><a href="#wrong">When things go wrong</a><a href="#limits">Limits</a></nav>
      <Link className="enter" href="/signin/">Sign in</Link><button className="more" aria-expanded={menu} aria-controls="menu" onClick={() => setMenu(!menu)}>{menu ? "Close" : "Menu"}</button></header></div>
    <main id="main">
      <section className="hero">{small !== undefined && <Padlock bright key={String(small)} follow from={{ ...place, turn: place.turn - .7 }} to={{ ...place, first: 1, second: 1, open: 1 }} />}
        <div className="wide"><div className="say"><h1>What can’t be undone takes two signatures</h1>
          <p>People and AI agents ask before they delete, grant or switch off something important. Others approve that exact operation on their phones. Only then does it run.</p>
          <div className="row"><Link className="go" href="/signin/">Sign in</Link><a className="see" href="#how">See one request, start to finish</a></div></div></div></section>
      <Film />
      <Covers />
      <section className="wrong" id="wrong"><div className="wide"><h2>When things go wrong, it says no</h2><dl>{cases.map(([q, a]) => <div key={q}><dt>{q}</dt><dd>{a}</dd></div>)}</dl></div></section>
      <section className="agents"><div className="wide"><div><h2>AI agents ask too</h2><p>One command connects the coding agents on a computer. When one is about to run a protected command itself, it is stopped and shown how to ask instead.</p></div>
        <ul>{agents.map((a) => <li key={a.id}><Logo names={a.logos} size={24} />{a.name}</li>)}</ul></div></section>
      <section className="limits" id="limits"><div className="wide"><h2>What it does not do</h2><div>
        <p><strong>It cannot close every door.</strong> If someone still holds another key to a system, they can use that system directly. Worlo protects it once the other keys are gone.</p>
        <p><strong>It guides agents, it does not cage them.</strong> The stop on an agent’s computer is a guide rail. The real protection is that no key is there to use.</p>
        <p><strong>It has not had an outside security review yet.</strong> Start with test accounts, and get one before you rely on it for anything important.</p></div></div></section>
      <section className="last"><div className="wide"><h2>Access is by invitation</h2><p>Your administrator sends a link that works once, and your device does the rest. There is no password.</p><Link className="go" href="/signin/">Sign in</Link></div></section>
    </main>
    <Foot />
  </div>;
}
