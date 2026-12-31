import type { Metadata } from "next";
import { Doc } from "../welcome/frame";

export const metadata: Metadata = { title: "Privacy at Worlo", description: "What Worlo stores about people, why, for how long, and who receives it." };
export default function Page() {
  return <Doc title="What Worlo knows about you" lead="Worlo stores what it needs to show who asked, who approved and what happened. There is no advertising, no tracking and no analytics.">
    <section><h2>What Worlo never gets</h2><p>Keys and passwords to your systems. They stay on your own computer, and so does the address of a Slack channel if you connect one. Worlo’s server never asks for them.</p></section>
    <section><h2>What is stored</h2><ul>
      <li>Your name, email address and groups, entered by your administrator.</li>
      <li>The public half of your passkeys. Your fingerprint or face never leaves your device.</li>
      <li>Your signed-in devices: browser and system name, when you signed in and when you last used it.</li>
      <li>Requests you make or decide, with the reason given, the target and the result.</li>
      <li>For each connected system, its name, the operations allowed there, and the facts approvers need to see, such as a database’s size or the customer on an invoice.</li>
      <li>The name you give each computer that holds keys, and when it was last online.</li>
      <li>Which coding agents are connected, and when each one and its token was last used, any limits you set, and the public half of the key that renews its token.</li>
      <li>If you use the key gate on your computer: each bot’s name, what it may do, and how many calls it made and had refused today. Not the calls themselves, and never a key.</li>
      <li>Incidents: what happened, who was involved and the notes administrators write.</li>
      <li>Your company’s name if an administrator adds it, and when you last opened your notifications.</li>
      <li>Subscriptions an administrator lists: name, plan, price, renewal date and who is responsible. No card or bank details.</li>
      <li>If someone turns on device health on a computer: its system version, and if disk encryption, the firewall, the screen lock and automatic updates are on. It is off until then.</li>
      <li>If you turn on phone notifications, the address your phone gives for them.</li></ul></section>
    <section><h2>Cookies</h2><p>One cookie keeps you signed in to the dashboard. Scripts on the page cannot read it, and it ends with your session. Visitors who are not signed in get no cookie.</p></section>
    <section><h2>How long it is kept</h2><p>Sessions are removed once they end. Requests and the evidence log are not deleted automatically, because they show who approved what. Daily backups are kept until 14 newer ones exist.</p></section>
    <section><h2>Who receives it</h2><ul>
      <li>People in your organisation see the requests and the evidence they have access to.</li>
      <li>A system you connected receives the operation you approved, such as GitHub for a GitHub repository.</li>
      <li>Phone notifications go through Apple, Google, Mozilla or Microsoft, encrypted for your phone.</li>
      <li>If you connect Slack, your own computer sends a short message about each request there to the channel you chose.</li></ul><p>Fonts, images and scripts all come from this server, so opening a page tells no other company about you.</p></section>
    <section><h2>Your information</h2><p>To see, correct or remove your information, ask the administrator who invited you. Entries in the evidence log cannot be changed one by one without breaking the proof that nothing was altered.</p></section>
  </Doc>;
}
