// The browser's own copy of the signing rules. It must agree byte for byte with
// packages/core in Go; both are tested against the same vectors.

export type Purpose = "enrol" | "signin" | "approve" | "deny" | "report";

export function canonical(v: unknown): string {
  if (v === null || typeof v === "boolean") return String(v);
  if (typeof v === "number") {
    if (!Number.isSafeInteger(v)) throw new Error("Only whole numbers are allowed");
    return String(v === 0 ? 0 : v);
  }
  if (typeof v === "string") {
    if (/[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/.test(v)) throw new Error("Text is not valid Unicode");
    return JSON.stringify(v);
  }
  if (Array.isArray(v)) return "[" + v.map(canonical).join(",") + "]";
  if (typeof v === "object") {
    const o = v as Record<string, unknown>;
    return "{" + Object.keys(o).sort().map((k) => canonical(k) + ":" + canonical(o[k])).join(",") + "}";
  }
  throw new Error("Unsupported value");
}

const enc = new TextEncoder();

export async function sha256(s: string): Promise<Uint8Array<ArrayBuffer>> {
  return new Uint8Array(await crypto.subtle.digest("SHA-256", enc.encode(s)));
}

export const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
export const digest = async (raw: string) => hex(await sha256(raw));
export const challenge = (purpose: Purpose, value: string) => sha256(`countersign/v1/${purpose}\n${value}`);
export const fingerprint = (person: string, credentialId: string, publicKey: string) =>
  digest(`countersign/v1/key\n${person}\n${credentialId}\n${publicKey}`);

export function b64(buf: ArrayBuffer | Uint8Array): string {
  let s = "";
  for (const x of buf instanceof Uint8Array ? buf : new Uint8Array(buf)) s += String.fromCharCode(x);
  return btoa(s).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
}

/** Makes invisible and direction-changing characters visible, so text cannot disguise itself. */
export function visible(s: string): string {
  return s.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Co}\p{Cn}]/gu, (c) =>
    c === "\u200c" || c === "\u200d" ? c : `[U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, "0")}]`);
}
