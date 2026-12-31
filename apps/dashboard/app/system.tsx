"use client";
import { catalog, providers } from "@countersign/web/catalog";
import { Icon } from "./icons";
import type { Req } from "./lib";

export function SystemLogo({ id, size = 24 }: { id: string; size?: number }) {
  return <span className="logos" aria-hidden="true">{id === "sandbox" ? <Icon name="practice" size={size} /> : <img src={`/logos/${id === "slackworkspace" ? "slack" : id}.svg`} alt="" width={size} height={size} />}</span>;
}
export const titleOf = (type: string) => catalog[type]?.title ?? type;
export const systemOf = (type: string) => providers[catalog[type]?.provider ?? ""] ?? type;
/** "github:acme/shop" as "GitHub, acme/shop". */
export const accountOf = (a: string) => { const i = a.indexOf(":"), p = a.slice(0, i); return p === "sandbox" ? "Practice" : `${providers[p] ?? p}, ${a.slice(i + 1)}`; };
/** Only the part after the app, for tables that already name the app. */
export const placeOf = (a: string) => a.startsWith("sandbox:") ? "Practice" : a.slice(a.indexOf(":") + 1);
export const targetOf = (r: Pick<Req, "parameters">) => Object.values(r.parameters).join(" · ");

/** A request's operation, with its system's logo and its exact target below. */
export function What({ r }: { r: Req }) {
  return <span className="what"><SystemLogo id={catalog[r.type]?.provider ?? "sandbox"} /><span><strong>{titleOf(r.type)}</strong><span className="quiet clip">{targetOf(r)}{!r.account.startsWith("sandbox:") && ` · ${accountOf(r.account)}`}</span></span></span>;
}
