// Shows notifications and opens the request. It keeps no copy of the app: an
// approval page must always be the current one, so nothing works offline.
import { visible } from "@countersign/web/core";
import { catalog } from "@countersign/web/catalog";

interface Note { id?: string; type?: string; account?: string; test?: boolean }
const sw = self as unknown as {
  addEventListener(type: string, f: (e: any) => void): void;
  skipWaiting(): Promise<void>;
  registration: { showNotification(title: string, o: object): Promise<void> };
  clients: { claim(): Promise<void>; matchAll(o: object): Promise<{ focus(): Promise<unknown>; postMessage(m: unknown): void }[]>; openWindow(u: string): Promise<unknown> };
};
const requestId = (v: unknown) => typeof v === "string" && /^req_[a-z0-9]+$/.test(v) ? v : "";

sw.addEventListener("install", (e) => e.waitUntil(sw.skipWaiting()));
sw.addEventListener("activate", (e) => e.waitUntil(sw.clients.claim()));
sw.addEventListener("push", (e) => {
  let n: Note = {};
  try { n = e.data?.json() ?? {}; } catch { /* still say that something waits */ }
  const id = requestId(n.id);
  // The words come from this app's own list, never from the message.
  const title = n.type && Object.hasOwn(catalog, n.type) ? catalog[n.type]!.title : "A request is waiting";
  e.waitUntil(n.test
    ? sw.registration.showNotification("Notifications work", { body: "New requests will appear like this.", icon: "/icon-192.png", tag: "test" })
    : sw.registration.showNotification("Approval needed", { body: n.account ? `${title}\n${visible(String(n.account)).slice(0, 80)}` : title, icon: "/icon-192.png", tag: id || "waiting", data: { id }, requireInteraction: true }));
});
sw.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const id = requestId(e.notification.data?.id);
  e.waitUntil((async () => {
    const [open] = await sw.clients.matchAll({ type: "window", includeUncontrolled: true });
    if (!open) return sw.clients.openWindow(id ? `/#${id}` : "/");
    await open.focus();
    open.postMessage({ open: id });
  })());
});
