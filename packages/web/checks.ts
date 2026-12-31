export type Answer = "on" | "off" | "unknown";
export interface Health { system: string; disk: Answer; firewall: Answer; screen_lock: Answer; updates: Answer }
export interface Computer { id: string; name: string; version: string; health: Health | null; last_seen_at: string | null; online: boolean; trusted_keys: number; connections: number }
export interface Watch { computers: Computer[]; latest: string }

/** Each check, why it matters and where to change it on a Mac. */
export const checks: [keyof Omit<Health, "system">, string, string, string][] = [
  ["disk", "Disk encryption", "Without it, whoever takes the computer can read its files.", "Privacy & Security, FileVault"],
  ["firewall", "Firewall", "Without it, other devices on the same network can reach programs on it.", "Network, Firewall"],
  ["screen_lock", "Screen lock", "Without it, anyone who walks past can use it after the screen goes dark.", "Lock Screen, Require password"],
  ["updates", "Automatic updates", "Without them, known holes stay open longer.", "General, Software Update"]];
export const offOn = (c: Computer) => c.health ? checks.filter(([k]) => c.health![k] === "off") : [];
/** True if the first version is older than the second. */
export const older = (a: string, b: string) => { const n = (v: string) => v.split(".").map(Number), x = n(a), y = n(b); for (let i = 0; i < 3; i++) if ((x[i] ?? 0) !== (y[i] ?? 0)) return (x[i] ?? 0) < (y[i] ?? 0); return false; };
