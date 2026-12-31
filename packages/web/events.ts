import { catalog } from "./catalog";

const titleOf = (type: string) => Object.hasOwn(catalog, type) ? catalog[type]!.title : type;

export interface Entry { seq: number; at: string; type: string; payload: string; hash: string }
export const words: Record<string, string> = {
  "request.created": "Request made", "request.sealed": "Details checked and locked", "request.decision": "Answer given", "request.cancelled": "Request cancelled", "request.expired": "No answer in time", "request.failed": "Request stopped", "request.unknown": "Not sure it worked",
  "incident.opened": "Alert opened", "incident.updated": "Alert updated", "stop.started": "Emergency stop", "stop.lift": "Agreed to end the stop", "settings.changed": "Settings changed", "principal.groups": "Groups changed", "principal.paused": "Account paused", "principal.resumed": "Pause ended",
  "subscription.added": "Subscription listed", "subscription.changed": "Subscription changed", "subscription.removed": "Subscription taken off the list", "agent.token_replaced": "Key replaced", "agent.code": "Setup code made", "agent.renewed": "Got a new key", "agent.renew_asked": "Old key stopped", "agent.key_copied": "Key may be copied", "agent.frozen": "Agent stopped", "agent.unfrozen": "Agent started again", "agent.limits": "Limits changed", "agent.limited": "Went past its limits", "bot.frozen": "Bot stopped", "bot.unfrozen": "Bot started again", "invite.cancelled": "Invitation cancelled", "executor.health": "Computer status",
  "intent.refused": "Blocked by your rules", "permit.redeemed": "Started", "execution.receipt": "Result", "person.added": "Person added", "agent.added": "Agent added", "principal.disabled": "Access turned off",
  "lockdown.started": "Account locked", "lockdown.lift": "Agreed to unlock", "passkey.enrolled": "Fingerprint or face added", "passkey.revoked": "Fingerprint or face removed", "session.started": "Signed in", "session.ended": "Signed out by hand", "executor.invited": "Computer invited", "executor.added": "Computer added", "executor.removed": "Computer removed", "executor.trust_changed": "Approvers changed",
};

/** One plain line about an entry. The full record is always one click away. */
export function summary(e: Entry, names: Record<string, string>): string {
  const p = JSON.parse(e.payload) as Record<string, unknown>, s = (k: string) => typeof p[k] === "string" ? p[k] as string : "", name = (k: string) => names[s(k)] ?? s(k);
  const by = s("by") ? `, by ${name("by")}` : "";
  switch (e.type) {
    case "subscription.added": case "subscription.changed": case "subscription.removed": case "invite.cancelled": return `${s("name")}${by}`; case "agent.token_replaced": return `${name("agent")}${by}`; case "executor.health": return `${name("executor")} ${p.on ? "started" : "stopped"} reporting`;
    case "agent.renewed": case "agent.key_copied": case "agent.renew_asked": case "agent.limits": case "agent.unfrozen": return `${name("agent")}${by}`; case "agent.frozen": return `${name("agent")}${by}${s("detail") ? `: ${s("detail")}` : ""}`;
    case "agent.limited": return `${name("agent")}: ${titleOf(s("type"))}. ${s("detail")}`; case "agent.code": return `${s("name")}, for ${name("owner")}${by}`; case "bot.frozen": case "bot.unfrozen": return `${s("name")} on ${name("executor")}${by}`;
    case "incident.opened": return `${s("title")}${by}`; case "incident.updated": return `${s("state")}${by}${s("note") ? `: ${s("note")}` : ""}`;
    case "stop.started": return `${s("reason")}${by}`; case "stop.lift": return `${name("by")}, ${p.signatures} of ${p.needed}`; case "settings.changed": return name("by");
    case "principal.groups": return `${name("principal")}: ${((p.to ?? []) as string[]).join(", ") || "none"}${by}`; case "principal.paused": return `${name("principal")}, for ${p.minutes} minutes`; case "principal.resumed": return `${name("principal")}${by}`;
    case "request.created": case "intent.refused": return `${name("requester")}: ${titleOf(s("type"))} (${Object.values((p.parameters ?? {}) as Record<string, string>).join(", ")})`;
    case "request.decision": return `${name("person")} ${({ approve: "approved", deny: "denied", report: "denied and reported" } as Record<string, string>)[s("verdict")] ?? s("verdict")}`;
    case "execution.receipt": { const r = JSON.parse(s("receipt")) as { state: string; detail: string }; return r.detail || r.state; }
    case "session.started": case "session.ended": return `${name("person")}${s("device") ? ` on ${s("device")}` : ""}${e.type === "session.ended" ? by : ""}`;
    case "passkey.enrolled": case "passkey.revoked": return `${name("person")}, for ${s("site") === "approver" ? "approvals" : "signing in"}`;
    case "person.added": return `${name("person")}${by}`; case "agent.added": return `${name("agent")}, owned by ${name("owner")}${by}`;
    case "principal.disabled": return `${name("principal")}${by}`; case "lockdown.started": return `${name("principal")}${by}: ${s("reason")}`;
    case "lockdown.lift": return `${name("by")}, ${p.signatures} of 2`; case "executor.trust_changed": return `${name("executor")}: ${p.trusted_keys === 1 ? "1 approver" : `${p.trusted_keys} approvers`}`; case "executor.added": case "executor.invited": case "executor.removed": return s("name");
  }
  return s("detail");
}

