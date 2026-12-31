import type { Metadata } from "next";
import { Doc } from "../welcome/frame";

export const metadata: Metadata = { title: "Security at Worlo", description: "How Worlo makes sure only the exact operation people approved can run, and what it cannot protect." };
export default function Page() {
  return <Doc title="How Worlo protects you" lead="Worlo is built so that taking over one part is not enough to run something nobody approved. Here is how, and where that ends.">
    <section><h2>The website cannot approve anything</h2><p>Requests, approvals and execution are three separate programs. The website only passes messages along. The program that runs operations is on your own computer. It checks every signature itself, against passkeys you accepted there by hand.</p></section>
    <section><h2>You sign what you see</h2><p>The approval page has its own address and shows the request from its signed copy. Your passkey signs the exact operation, target, account and time limit. If any of it changes afterwards, the signature no longer matches and nothing runs.</p></section>
    <section><h2>Checked again before it runs</h2><p>Just before running, that program reads the target once more. If a detail differs from what people approved, it stops. An approval works once and then cannot be used again.</p></section>
    <section><h2>Nobody approves their own request</h2><p>That includes requests from an AI agent they own. What cannot be undone needs two people. Attaching full administrator access in AWS is always refused.</p></section>
    <section><h2>No passwords</h2><p>People sign in with a passkey, so there is no password to guess, reuse or steal. Sessions end after 2 hours without use and after 12 hours in any case. Changing who has access needs a passkey used in the last 10 minutes.</p></section>
    <section><h2>Worlo never holds your keys</h2><p>Keys to your systems are typed on your own computer and stay there, in a folder only your user account can open. They are never sent to Worlo. The part of Worlo on our server refuses to start if someone gives it a key, and only runs a practice system.</p><p>Your computer gets work by asking for it, so you do not open anything in your firewall. If it is lost, an administrator removes it in the dashboard and it is cut off at once.</p></section>
    <section><h2>A record that shows tampering</h2><p>Every step is added to a log in which each entry includes a fingerprint of the one before it. Changing or removing an old entry breaks the chain, and a check finds it.</p></section>
    <section><h2>What Worlo cannot do</h2><ul>
      <li>If someone holds another key to a system, they can still use that system directly.</li>
      <li>The stop on a coding agent’s computer guides the agent. It is not a barrier against someone determined.</li>
      <li>Whoever can use your account on the computer that holds the keys can read them. That includes a coding agent running there as you, so keep the two apart.</li>
      <li>While that computer is off or asleep, nothing can run.</li>
      <li>Approvers can still make a wrong decision. Worlo shows the facts, and the judgement stays with people.</li></ul></section>
    <section><h2>Outside review</h2><p>Worlo has not had an outside security review yet. Start with test accounts, and get one before you rely on it for anything important.</p></section>
    <section><h2>Found a problem</h2><p>Tell the administrator who invited you, and do not try it on systems that are not yours. If a request looks wrong, choose Deny and report. That locks whoever asked until two administrators unlock them. An administrator can also stop everything at once. That cancels what is waiting and refuses anything new through Worlo. It cannot call back an operation that is already running, or stop someone who works directly in the other system.</p></section>
  </Doc>;
}
