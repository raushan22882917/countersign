import { canonical, digest, fingerprint, visible } from "@countersign/web/core";
import { createPasskey, signWithPasskey } from "@countersign/web/passkey";
import * as device from "./device";
import { offOn, older, type Computer } from "@countersign/web/checks";
import { summary, words, type Entry } from "@countersign/web/events";
import { catalog, providers, riskOf } from "@countersign/web/catalog";

interface Envelope {
  type: string; type_version: number; account: string; executor: string; org: string;
  parameters: Record<string, string>; target: Record<string, string>;
  requester: { person: string; person_name: string; agent: string; agent_name: string };
  justification: string; approvals_required: number; approver_groups: string[]; decide_by: string; execute_by: string;
}
interface Request { id: string; type: string; account: string; state: string; detail?: string; decided_by_me: boolean; created_at: string; updated_at: string; envelope: string; digest: string; person_id: string; approvals: number; requester: string; decide_by: string; parameters: Record<string, string>; rule: { approvals: number } }

interface Full extends Request { justification: string; requester_kind: string; person: string; decisions: { name: string; verdict: string; created_at: string }[]; timeline: { at: string; type: string }[] }

const app = document.getElementById("app")!;
let control = "";
let token = ""; // kept in memory only, so closing the page signs out
let me = { id: "", name: "", is_admin: false };
let timer: number | undefined;
let screen = 0; // grows with every new screen, so a slow answer never draws over a newer one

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
      const bar = b.closest(".actions"); bar ? bar.prepend(p) : b.isConnected ? b.after(p) : app.append(p);
    } finally { all.forEach((x) => (x.disabled = false)); }
  };
  return b;
}
type Look = "gold" | "home" | "review" | "plain" | "track";
/** Draws a new screen. The look decides the colours around it. */
function show(look: Look, ...c: Child[]) {
  clearInterval(timer); screen++;
  document.body.dataset.look = look;
  app.replaceChildren(...c); scrollTo(0, 0);
  document.querySelector("nav")?.remove();
  if ((look === "home" || look === "track") && me.is_admin) document.body.append(tabBar());
}
const paths = {
  back: "M16 10H4M8.500 5.500L4 10l4.500 4.500", next: "M7.500 4.500L13 10l-5.500 5.500", done: "M4.500 10.500l3.500 3.500 7.500-8", stop: "M10 17a7 7 0 100-14 7 7 0 000 14zM5.200 5.200l9.600 9.600",
  wait: "M10 17a7 7 0 100-14 7 7 0 000 14zM10 6v4.300l2.700 1.700", warn: "M10 3.500l7 12.500H3zM10 8.500v3.500M10 14v.2", bell: "M5 14V9a5 5 0 0110 0v5l1.500 1.500h-13zM8.500 17.500h3", phone: "M6 2.500h8v15H6zM9 15h2",
  shield: "M10 2.500l6 2.200v4.600c0 3.900-2.500 6.700-6 8.200-3.500-1.500-6-4.300-6-8.200V4.700z", list: "M7.500 5h9M7.500 10h9M7.500 15h9M3.500 5h.1M3.500 10h.1M3.500 15h.1", people: "M7.500 9.500a3 3 0 100-6 3 3 0 000 6zM2 16.500c0-3 2.200-5 5.500-5s5.500 2 5.500 5M13 3.800a3 3 0 010 5.400M15 12c1.900.7 3 2.300 3 4.500",
  computer: "M3 4h14v9H3zM7 16.500h6", bot: "M4 7.500h12v8H4zM10 7.500V4M7.500 11h.1M12.500 11h.1M8 4h4", practice: "M7.500 2.500h5M8.500 2.500v5L4 15.500a1.300 1.300 0 001.200 2h9.600a1.300 1.300 0 001.200-2l-4.500-8v-5M6.500 12.500h7",
};
function icon(name: keyof typeof paths, size = 20): SVGElement {
  const ns = "http://www.w3.org/2000/svg", v = document.createElementNS(ns, "svg"), d = document.createElementNS(ns, "path");
  for (const [k, x] of Object.entries({ viewBox: "0 0 20 20", width: size, height: size, fill: "none", stroke: "currentColor", "stroke-width": 1.6, "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true" })) v.setAttribute(k, String(x));
  d.setAttribute("d", paths[name]); v.append(d);
  return v;
}
function picture(src: string, cls: string, size: number): HTMLImageElement {
  const i = document.createElement("img"); i.src = src; i.alt = ""; i.className = cls; i.width = i.height = size;
  return i;
}
/** The logo of the app a request is for, by the app's own list. */
function logo(type: string, size: number): HTMLElement {
  const id = Object.hasOwn(catalog, type) ? catalog[type]!.provider : "sandbox";
  return el("span", "logo", id === "sandbox" ? icon("practice", size) : picture(`/logos/${id === "slackworkspace" ? "slack" : id}.svg`, "", size));
}
const accountOf = (a: string) => { const i = a.indexOf(":"), p = a.slice(0, i); return p === "sandbox" ? "Practice" : `${providers[p] ?? p}, ${visible(a.slice(i + 1))}`; };
const risk = (type: string) => { const { level } = riskOf(type); return el("span", `level ${level}`, `${level[0]!.toUpperCase()}${level.slice(1)} risk`); };
const clock = (s: number) => s > 0 ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}` : "Time is up";
/** Copies a text, for people who read it on the phone and need it on a computer. */
function copy(text: string) { const b = button("plain", "Copy code", async () => { await navigator.clipboard.writeText(text); b.textContent = "Copied"; }); return b; }
function list(items: [string, string][]) { return el("dl", "", ...items.flatMap(([k, v]) => [el("dt", "", visible(k)), el("dd", "", visible(v))])); }

async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(control + path, { method, credentials: "omit", headers: { ...(token && { Authorization: `Bearer ${token}` }), ...(body !== undefined && { "Content-Type": "application/json" }) }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch { throw new Error(method === "GET" ? "The server could not be reached." : "The server could not be reached. Nothing was decided."); }
  const out = await res.json().catch(() => ({}));
  if (res.status === 401 && token) { token = ""; signIn("Your session ended. Sign in again."); }
  if (!res.ok) throw new Error(out.error ?? "The server could not answer.");
  return out as T;
}

function signIn(note = "") {
  show("gold", picture("/lock-closed.webp", "lock", 300), el("h1", "", "Nothing runs without you"), el("p", "", note || "Sign in with your fingerprint or face to see what is waiting."),
    button("main navy", "Sign in", async () => {
      const o = await api<{ nonce: string }>("POST", "/v1/auth/options", { Purpose: "signin", Invite: "" });
      const assertion = await signWithPasskey(location.hostname, "signin", o.nonce);
      token = (await api<{ token: string }>("POST", "/v1/auth/signin", { nonce: o.nonce, assertion })).token;
      await home();
    }), el("p", "small", "First time here? Open Phone app in your Worlo dashboard and scan the code."));
}

function enrol(invite: string) {
  show("gold", picture("/lock-closed.webp", "lock", 300), el("h1", "", "Approve with a touch"), el("p", "", "Your fingerprint or face becomes the key. Set it up on the phone you will approve from, not on the computer that makes the requests."),
    button("main navy", "Create passkey", async () => {
      const o = await api<{ nonce: string; person: string; name: string }>("POST", "/v1/auth/options", { Purpose: "enrol", Invite: invite });
      const k = await createPasskey({ rpId: location.hostname, rpName: "Worlo approvals", person: o.person, name: o.name, site: "approver", nonce: o.nonce });
      token = (await api<{ token: string }>("POST", "/v1/auth/enrol", { nonce: o.nonce, invite, ...k })).token;
      history.replaceState(null, "", "/");
      const f = await fingerprint(o.person, k.assertion.credential_id, k.public_key);
      show("plain", el("h1", "", "Passkey created"), el("p", "", "One step is left. The computer that keeps your keys must accept this phone. Until then, your yes does not count."),
        el("section", "", el("h2", "", "Your phone’s code"), el("p", "quiet", "In the dashboard, open Connect, then Approvers. The guide asks for this code."), el("div", "code", f), copy(f)),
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
  if (await device.subscription()) return [...help, el("section", "setting", icon("bell"), el("div", "", el("h2", "", "Notifications are on"), el("p", "quiet", "This device tells you when a request arrives.")),
    button("link", "Turn off notifications", async () => { await device.turnOff(api); await waiting(); }))];
  if (device.isApple() && help.length) return help; // there they only work once installed
  return [...help, el("section", "", el("h2", "", "Get notified"), el("p", "quiet", "A request waits only a few minutes. A notification tells you the moment one arrives."),
    button("plain", "Turn on notifications", async () => { await device.turnOn(api); await waiting(); }))];
}

async function home() {
  me = (await api<{ me: typeof me }>("GET", "/v1/me")).me;
  device.refresh(api).catch(() => {});
  const id = location.hash.slice(1);
  return /^req_[a-z0-9]+$/.test(id) ? review(id) : tab(id);
}

const ended: Record<string, [string, string, keyof typeof paths]> = {
  approved: ["Starting", "amber", "wait"], executing: ["Running", "amber", "wait"], pending: ["Needs one more yes", "amber", "wait"], succeeded: ["Done", "green", "done"], failed: ["Did not run", "red", "stop"],
  unknown: ["Not sure it worked", "red", "warn"], denied: ["Denied", "red", "stop"], expired: ["No answer in time", "", "stop"], cancelled: ["Cancelled", "", "stop"],
};
const statusOf = (state: string) => { const [text, tone, i] = ended[state] ?? [state, "", "wait"]; return el("span", `status ${tone}`, icon(i, 16), text); };
const titleOf = (type: string) => Object.hasOwn(catalog, type) ? catalog[type]!.title : "Unknown action";
const whatOf = (r: Request) => visible(Object.values(r.parameters).join(" · "));

async function waiting() {
  from = "";
  history.replaceState(null, "", "/");
  const setup = await phoneSetup();
  let last = "", mineToDraw = 0;
  const draw = async () => {
    const [open, past] = await Promise.all([api<{ requests: Request[]; now?: string }>("GET", "/v1/requests?state=open"), api<{ requests: Request[] }>("GET", "/v1/requests?limit=25")]);
    if (mineToDraw && mineToDraw !== screen) return; // another screen opened meanwhile
    const all = open.requests.filter((r) => r.state === "pending");
    const todo = all.filter((r) => r.person_id !== me.id && !r.decided_by_me), mine = all.filter((r) => r.person_id === me.id).length;
    const recent = past.requests.filter((r) => r.decided_by_me).slice(0, 5);
    // Draw again only when something changed, so nothing moves under a finger.
    const now = JSON.stringify([todo.map((r) => r.id), mine, recent.map((r) => [r.id, r.state])]);
    if (now === last) return;
    last = now;
    const skew = open.now ? Date.parse(open.now) - Date.now() : 0, clocks: [HTMLElement, string][] = [];
    const items = todo.map((r) => {
      const time = el("span", "time", ""); clocks.push([time, r.decide_by]);
      const b = el("button", "item", logo(r.type, 28), el("span", "words", el("b", "", titleOf(r.type)), el("span", "", whatOf(r)), el("span", "quiet", `${accountOf(r.account)} · ${visible(r.requester)}`)), icon("next"), el("span", "foot", risk(r.type), time));
      b.onclick = () => { location.hash = r.id; };
      return b;
    });
    const hero = items.length ? el("div", "hero", el("h1", "", `${items.length} waiting for you`), el("p", "", "Open one to see what will happen."))
      : el("div", "hero calm", picture("/lock-closed.webp", "lock", 200), el("div", "", el("h1", "", "Nothing is waiting"), el("p", "", "New requests appear here on their own.")));
    show("home", hero, ...items,
      ...(mine ? [el("p", "note", icon("wait", 18), `${mine === 1 ? "1 request of yours is" : `${mine} requests of yours are`} waiting for someone else.`)] : []),
      ...(recent.length ? [el("h2", "over", "Your recent answers"), el("section", "recent", ...recent.map((r) => el("div", "", el("span", "words", el("b", "", titleOf(r.type)), el("span", "quiet", whatOf(r))), statusOf(r.state))))] : []),
      ...setup, el("p", "who", `Signed in as ${visible(me.name)}`, button("link", "Sign out", async () => { await api("POST", "/v1/auth/signout", {}).catch(() => {}); token = ""; me = { id: "", name: "", is_admin: false }; history.replaceState(null, "", "/"); signIn("You are signed out."); })));
    mineToDraw = screen;
    let beat = 0;
    const tick = () => { for (const [e, by] of clocks) e.textContent = clock(Math.floor((Date.parse(by) - Date.now() - skew) / 1000)); if (++beat % 4 === 0 && !document.hidden) draw().catch(() => {}); };
    tick(); timer = window.setInterval(tick, 1000);
  };
  await draw();
}

/** Follows an approved request until it has ended, and says how. */
async function follow(id: string, title: string) {
  const line = el("p", "", "The computer that keeps your keys checks your approval, then does exactly this, once."), h = el("h1", "", "Approved"), state = el("div", "", statusOf("approved"));
  const lock = picture("/lock.webp", "lock open", 300);
  show("gold", lock, h, el("p", "strong", title), state, line, button("main navy", "Back to list", waiting));
  const here = screen;
  for (let now = "approved", tries = 0; ["approved", "executing"].includes(now) && tries < 40; tries++) {
    const r = await api<Request>("GET", `/v1/requests/${id}?state=${now}&wait=20`).catch(() => undefined);
    if (here !== screen) return;
    if (!r) { await new Promise((ok) => setTimeout(ok, 3000)); if (here !== screen) return; continue; }
    now = r.state; state.replaceChildren(statusOf(now));
    if (now === "succeeded") { h.textContent = "Done"; line.textContent = "It ran once, exactly as you approved."; }
    else if (!["approved", "executing"].includes(now)) { lock.src = "/lock-closed.webp"; h.textContent = ended[now]?.[0] ?? "Ended"; line.textContent = r.detail ? visible(r.detail) : now === "unknown" ? "No answer came back. Check the app itself." : "Nothing was changed."; }
  }
}

async function review(id: string) {
  const r = await api<Full & { now: string }>("GET", `/v1/requests/${id}`);
  history.replaceState(null, "", `/#${id}`);
  const back = button("back", "Back to list", () => tab(from)); back.prepend(icon("back"));
  if (r.state !== "pending") return show("review", back, ...record(r));

  // Everything below comes from the bytes that will be signed, not from other
  // fields the server sent. If they do not check out, nothing can be signed.
  const e = JSON.parse(r.envelope) as Envelope;
  const op = Object.hasOwn(catalog, e.type) ? catalog[e.type] : undefined;
  const names = Object.keys(e.parameters).sort().join();
  if (canonical(e) !== r.envelope || !op || op.version !== e.type_version || names !== op.parameters.map((p) => p.name).sort().join())
    return show("plain", back, el("h1", "warn", "Do not approve this"), el("p", "", "The request does not match its contents, or this page does not understand it. Tell your security team."));
  const hash = await digest(r.envelope);

  const skew = Date.parse(r.now) - Date.now();
  const total = Math.max(1, (Date.parse(e.decide_by) - Date.parse(r.created_at)) / 1000);
  const time = el("span", "time", ""), bar = el("i", ""), track = el("div", "track", bar);
  const left = () => Math.max(0, Math.floor((Date.parse(e.decide_by) - Date.now() - skew) / 1000));
  const tick = () => {
    const s = left(); time.textContent = s ? `${clock(s)} left` : "Time is up"; bar.style.transform = `scaleX(${Math.min(1, s / total)})`; track.classList.toggle("late", s < 60);
    if (!s) { clearInterval(timer); box.replaceChildren(el("p", "quiet", "Time is up. Nothing will run.")); report.remove(); }
  };

  const decide = (verdict: "approve" | "deny" | "report") => async () => {
    const assertion = await signWithPasskey(location.hostname, verdict, hash);
    const out = await api<{ state: string }>("POST", `/v1/requests/${id}/decisions`, { verdict, assertion });
    history.replaceState(null, "", "/"); // answered, so signing in again opens the list
    if (out.state === "approved") return void follow(id, op.title); // not awaited: its buttons must work meanwhile
    const text = verdict === "report" ? ["Denied and reported", "Nothing will run. The requester is locked until two administrators unlock them."]
      : verdict === "deny" ? ["Denied", "Nothing will run."]
      : ["Your yes is saved", "One more person must agree before it runs."];
    show("gold", picture("/lock-closed.webp", "lock", 300), el("h1", "", text[0]!), el("p", "strong", op.title), el("p", "", text[1]!), button("main navy", "Back to list", waiting));
  };
  const own = e.requester.person === me.id;
  const box = own ? el("div", "actions", el("p", "quiet", "This is your own request. Someone else must decide."))
    : r.decided_by_me ? el("div", "actions", el("p", "quiet", "You already said yes. One more person must agree."))
    : el("div", "actions", button("plain", "Deny", decide("deny")), button("main", "Approve", decide("approve")));
  const report = own || r.decided_by_me ? el("div", "") : el("div", "report", el("p", "quiet", "Does something look wrong?"), button("danger", "Deny and report", decide("report")), el("p", "small", "This also locks whoever asked."));
  const { why } = riskOf(e.type);

  show("review", back,
    el("div", "title", logo(e.type, 36), el("div", "", el("h1", "", op.title), el("p", "quiet", accountOf(e.account)))),
    el("div", "clock", time, risk(e.type)), track,
    el("section", "exact", el("h2", "", "Exactly this will run"), list(op.parameters.map((p) => [p.label, e.parameters[p.name]!])),
      el("p", "effect", op.effect), el("p", op.reversible ? "undo" : "undo warn", icon(op.reversible ? "back" : "warn", 18), op.reversible ? "This can be undone." : "This cannot be undone.")),
    ...(Object.keys(e.target).length ? [el("section", "", el("h2", "", "How it looks right now"), list(Object.entries(e.target)))] : []),
    el("section", "", el("h2", "", "Who is asking"), list([...(e.requester.agent ? [["AI agent", e.requester.agent_name] as [string, string]] : []), [e.requester.agent ? "Belongs to" : "Person", e.requester.person_name], ["Approvals", `${r.approvals} of ${e.approvals_required}`]]),
      el("h2", "reason", "Their reason"), el("blockquote", "", visible(e.justification)), el("p", "small", "Worlo cannot check if this is true.")),
    report,
    el("details", "", el("summary", "", "Technical details"), el("p", "small", `${why}.`), el("p", "small", "Your fingerprint or face signs exactly this:"), el("pre", "", visible(JSON.stringify(e, null, 2).replaceAll("\n", "\u2028"))
      .replaceAll("[U+2028]", "\n")), el("div", "code", hash)),
    box,
  );
  tick();
  timer = window.setInterval(tick, 1000);
}

async function start() {
  void device.register();
  control = (await (await fetch("/config.json")).json()).control;
  if (!window.PublicKeyCredential) return show("plain", el("h1", "", "This browser cannot use passkeys"), el("p", "", "Open this page in a current version of Safari, Chrome, Edge or Firefox."));
  const invite = location.hash.startsWith("#enrol=") ? location.hash.slice(7) : "";
  invite ? enrol(invite) : signIn();
}
/** A request that has ended or is running: what was asked, who answered and how it went. */
function record(r: Full): Child[] {
  const op = Object.hasOwn(catalog, r.type) ? catalog[r.type] : undefined;
  const said = { approve: "Said yes", deny: "Said no", report: "Said no and reported it" } as Record<string, string>;
  return [el("div", "title", logo(r.type, 36), el("div", "", el("h1", "", titleOf(r.type)), el("p", "quiet", accountOf(r.account)))),
    el("div", "clock", statusOf(r.state), risk(r.type)),
    el("section", "exact", el("h2", "", "What was asked"), list(Object.entries(r.parameters).map(([k, v]) => [op?.parameters.find((p) => p.name === k)?.label ?? k, v])), ...(r.detail ? [el("p", "effect", visible(r.detail))] : [])),
    el("section", "", el("h2", "", "Who asked"), list([[r.requester_kind === "agent" ? "AI agent" : "Person", r.requester], ...(r.requester_kind === "agent" ? [["Belongs to", r.person] as [string, string]] : []), ["When", when(r.created_at)]]),
      el("h2", "reason", "Their reason"), el("blockquote", "", visible(r.justification)), el("p", "small", "Worlo cannot check if this is true.")),
    el("section", "rows", el("h2", "", "Who answered"), ...(r.decisions.length ? r.decisions.map((d) => row(icon(d.verdict === "approve" ? "done" : "stop"), visible(d.name), `${said[d.verdict] ?? d.verdict}, ${when(d.created_at)}`)) : [el("p", "quiet", "Nobody.")])),
    el("section", "rows", el("h2", "", "Step by step"), ...r.timeline.map((t) => el("div", "step", el("span", "", words[t.type] ?? t.type), el("span", "quiet", exact.format(new Date(t.at))))))];
}

/* ---- Tracking, for administrators. It only reads: changes are made in the dashboard. ---- */
let from = ""; // the list to go back to
const pages: Record<string, [string, keyof typeof paths, () => Promise<void>]> = { "": ["Approve", "done", waiting], overview: ["Overview", "shield", overview], activity: ["Activity", "list", activity], team: ["Team", "people", team] };
function tab(id: string): Promise<void> { return (me.is_admin && Object.hasOwn(pages, id) ? pages[id]![2] : waiting)(); }
function tabBar(): HTMLElement {
  const nav = el("nav", ""); nav.setAttribute("aria-label", "Pages");
  for (const [id, [name, pic]] of Object.entries(pages)) {
    const b = el("button", "", icon(pic, 22), name); if (id === from) b.setAttribute("aria-current", "page");
    b.onclick = () => { if (id === from) scrollTo({ top: 0 }); else if (id) location.hash = id; else tab("").catch(() => {}); };
    nav.append(b);
  }
  return nav;
}
const exact = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "numeric", minute: "2-digit", second: "2-digit" });
const day = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "numeric", minute: "2-digit" });
function when(at: string): string {
  const s = (Date.now() - Date.parse(at)) / 1000;
  return s < 60 ? "just now" : s < 3600 ? `${Math.floor(s / 60)} min ago` : s < 86400 ? `${Math.floor(s / 3600)} h ago` : day.format(new Date(at));
}
const many = (n: number, one: string, more: string) => n === 1 ? `1 ${one}` : `${n} ${more}`;
const badge = (text: string, tone = "") => el("span", `status ${tone}`, text);
/** One line of a list: picture, name, a quiet line below it and a state. With an address it can be tapped. */
function row(pic: Element, name: string, text: string, state?: Element, go?: string): HTMLElement {
  const r = el(go ? "button" : "div", "row", pic, el("span", "words", el("b", "", name), el("span", "quiet", text)), ...(state ? [state] : []));
  if (go) r.onclick = () => { location.hash = go; };
  return r;
}
const group = (title: string, rows: HTMLElement[], none: string) => [el("h2", "over", title), el("section", "rows", ...(rows.length ? rows : [el("p", "quiet", none)]))];

/** Shows a page and keeps it current. It is redrawn only when something changed, and says so when it is out of date. */
async function live<T>(id: string, title: string, load: () => Promise<T>, draw: (d: T) => Child[], tools: Child[] = []): Promise<() => Promise<void>> {
  from = id; history.replaceState(null, "", `/#${id}`);
  const body = el("div", ""), late = el("p", "error", ""); late.hidden = true;
  body.append(el("p", "quiet", "Loading…"));
  show("track", el("h1", "", title), late, ...tools, body);
  const here = screen; let last = "", turn = 0;
  const refresh = async () => {
    const mine = ++turn;
    try {
      const d = await load();
      if (here !== screen || mine !== turn) return;
      late.hidden = true;
      // Computers say hello every few seconds. That alone is not a change, but the minute shown is.
      const now = JSON.stringify(d, (k, v) => k === "last_seen_at" ? "" : v) + Math.floor(Date.now() / 60000);
      if (now !== last) { last = now; body.replaceChildren(...draw(d)); }
    } catch (e) { if (here === screen && mine === turn) { late.textContent = `${last ? "This may be out of date. " : ""}${(e as Error).message}`; late.hidden = false; if (!last) body.replaceChildren(); } }
  };
  timer = window.setInterval(() => { if (!document.hidden) void refresh(); }, 5000);
  await refresh();
  return refresh;
}

interface Alert { id: string; title: string; detail: string; severity: "high" | "medium" | "low"; state: string; principal: string | null; request_id: string | null; opened_by: string | null; opened_at: string }
interface Watched { counts: { waiting: number; running: number; refused: number; denied: number; admins: number; approvers: number }; stop: { reason: string; started_at: string }[]; incidents: Alert[]; computers: Computer[]; latest: string;
  held: { id: string; name: string; kind: string; reason: string; since: string | null; until: string | null }[]; events: Entry[]; names: Record<string, string> }
function alertCard(a: Alert): HTMLElement {
  const state = { open: "Open", investigating: "Being looked at", resolved: "Closed" }[a.state] ?? a.state;
  return el("details", "row alert", el("summary", "", el("span", "words", el("b", "", visible(a.title)), el("span", "quiet", `${state}, ${when(a.opened_at)}`)), el("span", `level ${a.severity}`, { high: "Serious", medium: "Medium", low: "Minor" }[a.severity])),
    ...(a.detail ? [el("p", "", visible(a.detail))] : []), el("p", "small", [a.principal && `About ${visible(a.principal)}`, `opened by ${a.opened_by ? visible(a.opened_by) : "Worlo"}`].filter(Boolean).join(", ")),
    ...(a.request_id ? [button("link", "See the request", async () => { location.hash = a.request_id!; })] : []));
}
function eventRow(e: Entry, names: Record<string, string>): HTMLElement {
  let text = "", id = "";
  try { text = visible(summary(e, names).replace("Sandbox executor", "Practice computer")); const p = JSON.parse(e.payload); id = String(p.request ?? p.id ?? ""); } catch { /* the name of the event is still shown */ }
  return row(el("span", "dot"), words[e.type] ?? e.type, `${text ? `${text} · ` : ""}${when(e.at)}`, undefined, /^req_[a-z0-9]+$/.test(id) ? id : undefined);
}

async function overview() {
  await live("overview", "Overview", () => api<Watched>("GET", "/v1/watch"), (d) => {
    const fix: HTMLElement[] = [], add = (tone: string, pic: keyof typeof paths, name: string, text: string) => fix.push(row(el("span", tone, icon(pic)), name, text));
    const high = d.incidents.filter((i) => i.severity === "high").length;
    if (high) add("red", "warn", many(high, "serious alert is open", "serious alerts are open"), "Find out what happened. Details are below.");
    for (const c of d.computers) {
      const off = offOn(c), name = visible(c.name);
      if (off.length) add("red", "warn", `${name} could be safer`, `${off.map(([, n]) => n).join(", ")} off.`);
      if (!c.online) add("amber", "computer", `${name} is off`, c.connections ? "Approved actions for its apps cannot run until it is back on." : "Nothing is connected on it.");
      if (c.version && older(c.version, d.latest)) add("amber", "computer", `${name} needs an update`, `It runs version ${visible(c.version)}. Version ${d.latest} is ready.`);
    }
    if (d.counts.approvers < 2) add("amber", "people", d.counts.approvers ? "Only one person can approve" : "Nobody can approve yet", "Permanent changes need two people.");
    if (d.counts.admins < 2) add("amber", "people", "There is only one administrator", "If they lose their device, nobody can manage Worlo.");
    const n = (v: number, t: string) => el("div", "", el("b", "", String(v)), el("span", "", t));
    return [...(d.stop[0] ? [el("section", "stopped", icon("stop"), el("div", "", el("h2", "", "Everything is stopped"), el("p", "", visible(d.stop[0].reason)), el("p", "small", `Since ${when(d.stop[0].started_at)}. End it from the dashboard.`)))] : []),
      el("section", "numbers", n(d.counts.waiting, "Waiting"), n(d.counts.running, "Running"), n(d.counts.refused + d.counts.denied, "Blocked this week")),
      ...group(fix.length ? "Things to fix" : "All good", fix, "Nothing needs your attention. Worlo only sees what goes through it."),
      ...group("Open alerts", d.incidents.map(alertCard), "None."),
      ...(d.held.length ? group("Stopped people and agents", d.held.map((p) => row(icon(p.kind === "agent" ? "bot" : "people"), visible(p.name), p.until ? `Paused until ${day.format(new Date(p.until))}` : `${visible(p.reason)}, ${when(p.since!)}`, badge(p.until ? "Paused" : p.reason === "Frozen" ? "Stopped" : "Locked", p.until ? "amber" : "red"))), "") : []),
      ...group("Recent safety activity", d.events.slice(0, 5).map((e) => eventRow(e, d.names)), "None yet."),
      el("p", "small", "You can look at everything here. To change something, open the dashboard.")];
  });
}

let kind: "requests" | "alerts" | "history" = "requests";
async function activity() {
  const search = el("input", "search") as HTMLInputElement; search.type = "search"; search.placeholder = "Search"; search.maxLength = 100; search.setAttribute("aria-label", "Search"); search.enterKeyHint = "search";
  const picks = el("div", "picks"), more = button("plain", "Show more", async () => { size += 50; await refresh(); });
  let size = 50, refresh = async () => {};
  for (const [k, t] of [["requests", "Requests"], ["alerts", "Alerts"], ["history", "All history"]] as const) {
    const b = el("button", "", t); b.setAttribute("aria-pressed", String(k === kind));
    b.onclick = () => { if (k === kind) return; kind = k; size = 50; for (const x of picks.children) x.setAttribute("aria-pressed", String(x === b)); void refresh(); };
    picks.append(b);
  }
  let wait: number | undefined;
  search.oninput = () => { clearTimeout(wait); wait = window.setTimeout(() => { size = 50; void refresh(); }, 300); };
  search.onkeydown = (e) => { if (e.key === "Enter") search.blur(); }; // puts the keyboard away
  type Loaded = { kind: string; requests: Request[]; alerts: Alert[]; events: Entry[]; names: Record<string, string>; more: boolean };
  const load = async (): Promise<Loaded> => {
    const q = `q=${encodeURIComponent(search.value.trim())}`, out: Loaded = { kind, requests: [], alerts: [], events: [], names: {}, more: false };
    if (out.kind === "alerts") {
      const [a, b] = await Promise.all([api<{ incidents: Alert[] }>("GET", `/v1/incidents?${q}`), api<{ incidents: Alert[] }>("GET", `/v1/incidents?state=resolved&${q}`)]);
      out.alerts = [...a.incidents, ...b.incidents]; out.more = out.alerts.length > size; out.alerts = out.alerts.slice(0, size);
    } else if (out.kind === "history") {
      for (let before = ""; ;) {
        const h = await api<{ evidence: Entry[]; names: Record<string, string>; more: boolean }>("GET", `/v1/evidence?${q}${before && `&before=${before}`}`);
        out.events.push(...h.evidence); out.names = h.names ?? {}; out.more = h.more;
        if (!h.more || out.events.length >= size) break;
        before = String(h.evidence.at(-1)!.seq);
      }
    } else {
      for (let before = ""; ;) {
        const r = await api<{ requests: Request[]; more: boolean }>("GET", `/v1/requests?limit=50&${q}${before && `&before=${before}`}`);
        out.requests.push(...r.requests); out.more = r.more;
        if (!r.more || out.requests.length >= size) break;
        before = r.requests.at(-1)!.id;
      }
    }
    return out;
  };
  refresh = await live("activity", "Activity", load, (d) => {
    const rows = d.kind === "alerts" ? d.alerts.map(alertCard) : d.kind === "history" ? d.events.map((e) => eventRow(e, d.names))
      : d.requests.map((r) => row(logo(r.type, 24), titleOf(r.type), `${whatOf(r)} · ${visible(r.requester)}, ${when(r.created_at)}`, r.state === "pending" ? badge("Waiting", "amber") : statusOf(r.state), r.id));
    return [el("section", "rows", ...(rows.length ? rows : [el("p", "quiet", search.value.trim() ? "Nothing matches." : "Nothing yet.")])), ...(d.more ? [more] : [])];
  }, [picks, search]);
}

interface Team { agents: { id: string; name: string; owner: string; used_at: string | null; frozen_at: string | null; locked: boolean; asked: number }[]; bots: { name: string; computer: string; online: boolean; frozen_at: string | null }[]; people: { id: string; name: string; is_admin: boolean; groups: string[]; seen_at: string | null }[]; computers: Computer[]; latest: string }
async function team() {
  await live("team", "Team", async (): Promise<Team> => {
    const [a, w] = await Promise.all([api<Omit<Team, "computers" | "latest">>("GET", "/v1/agents"), api<Watched>("GET", "/v1/watch")]);
    return { ...a, computers: w.computers, latest: w.latest };
  }, (d) => [
    ...group("AI agents", d.agents.map((a) => row(icon("bot"), visible(a.name), `${visible(a.owner)} · ${a.used_at ? `used ${when(a.used_at)}` : "never used"} · ${many(a.asked, "request", "requests")} today`,
      a.frozen_at ? badge("Stopped", "red") : a.locked ? badge("Locked", "red") : badge("On", "green"))), "No agents yet."),
    ...(d.bots.length ? group("Bots", d.bots.map((b) => row(icon("bot"), visible(b.name), `On ${visible(b.computer)}`, b.frozen_at ? badge("Stopped", "red") : b.online ? badge("On", "green") : badge("Off"))), "") : []),
    ...group("Computers", d.computers.map((c) => row(icon("computer"), visible(c.name), `${many(c.connections, "app", "apps")} connected${c.version ? ` · version ${visible(c.version)}` : ""}${offOn(c).length ? ` · ${offOn(c).map(([, n]) => n).join(", ")} off` : ""}`, c.online ? badge("On", "green") : badge("Off", "red"))), "No computers yet."),
    ...group("People", d.people.map((p) => row(icon("people"), visible(p.name), `${[p.is_admin && "Administrator", p.groups.includes("approvers") && "Approver"].filter(Boolean).join(", ") || "Member"} · ${p.seen_at ? `last here ${when(p.seen_at)}` : "never signed in"}`)), "Nobody yet."),
  ]);
}

// A tapped notification or list item opens its request, signing in first if needed.
function openRequest(id: string) {
  const req = /^req_[a-z0-9]+$/.test(id);
  if (id && !req && !Object.hasOwn(pages, id)) return;
  history.replaceState(null, "", id ? `/#${id}` : "/");
  if (token) (req ? review(id) : tab(id)).catch((e) => { if (token) show("plain", el("h1", "", "That did not work"), el("p", "error", e.message), button("main", "Back to list", waiting)); });
}
window.addEventListener("hashchange", () => location.hash.startsWith("#enrol=") ? location.reload() : openRequest(location.hash.slice(1)));
navigator.serviceWorker?.addEventListener("message", (e) => { if (e.data?.open) openRequest(String(e.data.open)); });
device.watchInstall(() => { if (token && document.body.dataset.look === "home") waiting().catch(() => {}); });
start().catch(() => show("plain", el("h1", "", "The page could not start"), el("p", "", "Check your connection, then reload.")));
