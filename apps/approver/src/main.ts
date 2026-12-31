import { canonical, digest, fingerprint, visible } from "@countersign/web/core";
import { createPasskey, signWithPasskey } from "@countersign/web/passkey";
import * as device from "./device";
import { catalog, providers, riskOf } from "@countersign/web/catalog";

interface Envelope {
  type: string; type_version: number; account: string; executor: string; org: string;
  parameters: Record<string, string>; target: Record<string, string>;
  requester: { person: string; person_name: string; agent: string; agent_name: string };
  justification: string; approvals_required: number; approver_groups: string[]; decide_by: string; execute_by: string;
}
interface Request { id: string; type: string; account: string; state: string; envelope: string; digest: string; person_id: string; approvals: number; requester: string; decide_by: string }

const app = document.getElementById("app")!;
let control = "";
let token = ""; // kept in memory only, so closing the page signs out
let me = { id: "", name: "" };
let timer: number | undefined;

type Child = Node | string;
function el(tag: string, cls: string, ...children: Child[]): HTMLElement {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children); // strings become text nodes, never HTML
  return e;
}
function button(cls: string, label: string, run: () => Promise<void>): HTMLButtonElement {
  const b = el("button", cls, label) as HTMLButtonElement;
  b.onclick = async () => {
    const all = app.querySelectorAll("button");
    all.forEach((x) => (x.disabled = true));
    app.querySelector(".error")?.remove();
    try { await run(); } catch (e) {
      const p = el("p", "error", e instanceof Error ? e.message : "Something went wrong.");
      p.setAttribute("role", "alert");
      b.isConnected ? b.after(p) : app.append(p);
    } finally { all.forEach((x) => (x.disabled = false)); }
  };
  return b;
}
function show(...c: Child[]) { clearInterval(timer); app.replaceChildren(...c); }
function list(items: [string, string][]) { return el("dl", "", ...items.flatMap(([k, v]) => [el("dt", "", visible(k)), el("dd", "", visible(v))])); }

async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(control + path, { method, credentials: "omit", headers: { ...(token && { Authorization: `Bearer ${token}` }), ...(body !== undefined && { "Content-Type": "application/json" }) }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch { throw new Error("The server could not be reached. Nothing was decided."); }
  const out = await res.json().catch(() => ({}));
  if (res.status === 401 && token) { token = ""; signIn("Your session ended. Sign in again."); }
  if (!res.ok) throw new Error(out.error ?? "The server could not answer.");
  return out as T;
}

function signIn(note = "") {
  show(el("h1", "", "Sign in to approve"), el("p", "quiet", note || "Use the approval passkey you created on this device."),
    button("main", "Sign in with passkey", async () => {
      const o = await api<{ nonce: string }>("POST", "/v1/auth/options", { Purpose: "signin", Invite: "" });
      const assertion = await signWithPasskey(location.hostname, "signin", o.nonce);
      token = (await api<{ token: string }>("POST", "/v1/auth/signin", { nonce: o.nonce, assertion })).token;
      await home();
    }));
}

function enrol(invite: string) {
  show(el("h1", "", "Create your approval passkey"), el("p", "", "You will use it to approve or deny requests. Create it on the phone or computer you will approve from, not the one you make requests from."),
    button("main", "Create passkey", async () => {
      const o = await api<{ nonce: string; person: string; name: string }>("POST", "/v1/auth/options", { Purpose: "enrol", Invite: invite });
      const k = await createPasskey({ rpId: location.hostname, rpName: "Worlo approvals", person: o.person, name: o.name, site: "approver", nonce: o.nonce });
      token = (await api<{ token: string }>("POST", "/v1/auth/enrol", { nonce: o.nonce, invite, ...k })).token;
      history.replaceState(null, "", "/");
      const f = await fingerprint(o.person, k.assertion.credential_id, k.public_key);
      show(el("h1", "", "Passkey created"), el("p", "", "It cannot approve anything yet. Accept this fingerprint on each computer that holds keys, or read it to the person who runs one."),
        el("section", "", el("h2", "", "Your key fingerprint"), el("div", "code", f)),
        ...installHelp(), button("main", "Continue", home));
    }));
}

/** What this phone still needs before requests reach it. */
function installHelp(): Child[] {
  if (device.installed()) return [];
  if (device.canInstall()) return [el("section", "", el("h2", "", "Install the app"), el("p", "", "Open it like any other app and get a notification for each request."),
    button("plain", "Install", async () => { await device.install(); if (token) await home(); }))];
  if (device.isApple()) return [el("section", "", el("h2", "", "Put the app on your Home Screen"), el("ol", "",
    el("li", "", "In Safari, tap the Share button."), el("li", "", "Choose Add to Home Screen, then Add."), el("li", "", "Open Worlo from your Home Screen and sign in with the same passkey.")),
    el("p", "quiet", "iPhone only sends notifications to apps added this way."))];
  if (device.isAndroid()) return [el("section", "", el("h2", "", "Install the app"), el("p", "", "In Chrome, open the menu and choose Add to Home screen, then Install."))];
  return [];
}

async function phoneSetup(): Promise<Child[]> {
  const help = installHelp();
  if (help.length && !device.canNotify()) return help;
  if (!device.canNotify()) return [];
  if (await device.subscription()) return [...help, el("p", "quiet", "Notifications are on for this device."),
    button("danger", "Turn off notifications", async () => { await device.turnOff(api); await waiting(); })];
  if (device.isApple() && help.length) return help; // there they only work once installed
  return [...help, el("section", "", el("h2", "", "Get notified"), el("p", "", "You have five minutes to decide each request. A notification tells you when one arrives."),
    button("plain", "Turn on notifications", async () => { await device.turnOn(api); await waiting(); }))];
}

async function home() {
  me = (await api<{ me: { id: string; name: string } }>("GET", "/v1/me")).me;
  device.refresh(api).catch(() => {});
  const id = location.hash.slice(1);
  return /^req_[a-z0-9]+$/.test(id) ? review(id) : waiting();
}

async function waiting() {
  history.replaceState(null, "", "/");
  const setup = await phoneSetup();
  const draw = async () => {
    const all = (await api<{ requests: Request[] }>("GET", "/v1/requests?state=open")).requests.filter((r) => r.state === "pending");
    const mine = all.filter((r) => r.person_id === me.id).length;
    const items = all.filter((r) => r.person_id !== me.id).map((r) => {
      const b = el("button", "item", el("b", "", catalog[r.type]?.title ?? "Unknown operation"), el("span", "quiet", visible(`${r.account} · asked by ${r.requester}`)));
      b.onclick = () => { review(r.id).catch((e) => show(el("p", "error", e.message), button("plain", "Back", waiting))); };
      return b;
    });
    show(el("h1", "", items.length ? `${items.length} waiting for you` : "Nothing is waiting"),
      ...(items.length ? items : [el("p", "quiet", "New requests appear here on their own.")]),
      ...(mine ? [el("p", "quiet", `${mine === 1 ? "1 request of yours is" : `${mine} requests of yours are`} waiting. Someone else must decide.`)] : []), ...setup);
    timer = window.setInterval(() => { if (!document.hidden) draw().catch(() => {}); }, 4000);
  };
  await draw();
}

async function review(id: string) {
  const r = await api<Request & { now: string }>("GET", `/v1/requests/${id}`);
  history.replaceState(null, "", `/#${id}`);
  const back = button("plain", "Back to list", waiting);
  if (r.state !== "pending") return show(el("h1", "", "No longer waiting"), el("p", "quiet", `This request is ${r.state}.`), back);

  // Everything below comes from the bytes that will be signed, not from other
  // fields the server sent. If they do not check out, nothing can be signed.
  const e = JSON.parse(r.envelope) as Envelope;
  const op = Object.hasOwn(catalog, e.type) ? catalog[e.type] : undefined;
  const names = Object.keys(e.parameters).sort().join();
  if (canonical(e) !== r.envelope || !op || op.version !== e.type_version || names !== op.parameters.map((p) => p.name).sort().join())
    return show(el("h1", "warn", "Do not approve this"), el("p", "", "The request does not match its contents, or this page does not understand it. Tell your security team."), back);
  const hash = await digest(r.envelope);

  const skew = Date.parse(r.now) - Date.now();
  const time = el("span", "time", "");
  const left = () => Math.max(0, Math.floor((Date.parse(e.decide_by) - Date.now() - skew) / 1000));
  const tick = () => { const s = left(); time.textContent = s ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")} left` : "Time is up"; if (!s) box.replaceChildren(back); };

  const decide = (verdict: "approve" | "deny" | "report") => async () => {
    const assertion = await signWithPasskey(location.hostname, verdict, hash);
    const out = await api<{ state: string }>("POST", `/v1/requests/${id}/decisions`, { verdict, assertion });
    const text = verdict === "report" ? ["Denied and reported", "The requester is locked. Two administrators must unlock them."]
      : verdict === "deny" ? ["Denied", "Nothing will run."]
      : out.state === "approved" ? ["Approved", "The computer that holds the keys will check your signature, then run exactly this operation once."]
      : ["Your approval is recorded", "Someone else still needs to approve."];
    show(el("h1", "", text[0]!), el("p", "", text[1]!), button("main", "Back to list", waiting));
  };
  const own = e.requester.person === me.id;
  const box = own ? el("div", "actions", el("p", "quiet", "This is your own request. Someone else must decide."), back)
    : el("div", "actions", button("main", "Approve with passkey", decide("approve")), button("plain", "Deny", decide("deny")), button("danger", "Deny and report as suspicious", decide("report")), back);

  show(
    el("h1", "", op.title),
    el("p", "", time, ` · ${providers[op.provider] ?? op.provider} · ${visible(e.account)}`),
    el("section", "", el("h2", "", "Exactly this will run"), list(op.parameters.map((p) => [p.label, e.parameters[p.name]!]))),
    el("section", "", el("h2", "", "What it does"), el("p", "", op.effect), op.reversible ? el("div", "", "This can be undone.") : el("div", "warn", "This cannot be undone."), el("p", "", `Risk: ${riskOf(e.type).level}. ${riskOf(e.type).why}.`)),
    el("section", "", el("h2", "", "Target right now"), list(Object.entries(e.target))),
    el("section", "", el("h2", "", "Who is asking"), list([...(e.requester.agent ? [["Agent", e.requester.agent_name] as [string, string]] : []), [e.requester.agent ? "Owner" : "Person", e.requester.person_name], ["Approvals", `${r.approvals} of ${e.approvals_required}`]])),
    el("section", "", el("h2", "", "Their reason (not verified)"), el("blockquote", "", visible(e.justification))),
    box,
    el("details", "", el("summary", "", "Signed details"), el("pre", "", visible(JSON.stringify(e, null, 2).replaceAll("\n", "\u2028"))
      .replaceAll("[U+2028]", "\n")), el("div", "code", hash)),
  );
  tick();
  timer = window.setInterval(tick, 1000);
}

async function start() {
  void device.register();
  control = (await (await fetch("/config.json")).json()).control;
  if (!window.PublicKeyCredential) return show(el("h1", "", "This browser cannot use passkeys"), el("p", "", "Open this page in a current version of Safari, Chrome, Edge or Firefox."));
  const invite = location.hash.startsWith("#enrol=") ? location.hash.slice(7) : "";
  invite ? enrol(invite) : signIn();
}
// A tapped notification opens its request, signing in first if needed.
function openRequest(id: string) {
  if (!/^req_[a-z0-9]+$/.test(id)) return;
  history.replaceState(null, "", `/#${id}`);
  if (token) home().catch((e) => show(el("p", "error", e.message), button("plain", "Back", waiting)));
}
window.addEventListener("hashchange", () => location.hash.startsWith("#enrol=") ? location.reload() : openRequest(location.hash.slice(1)));
navigator.serviceWorker?.addEventListener("message", (e) => openRequest(String(e.data?.open ?? "")));
device.watchInstall(() => { if (token && location.hash === "" && !app.querySelector(".actions")) waiting().catch(() => {}); });
start().catch(() => show(el("h1", "", "The page could not start"), el("p", "", "Check your connection, then reload.")));
