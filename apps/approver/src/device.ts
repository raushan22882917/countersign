// Installing the app and turning on notifications.
import { b64 } from "@countersign/web/core";

interface InstallPrompt extends Event { prompt(): Promise<void>; userChoice: Promise<{ outcome: string }> }
let installPrompt: InstallPrompt | undefined;
export function watchInstall(changed: () => void) {
  addEventListener("beforeinstallprompt", (e) => { e.preventDefault(); installPrompt = e as InstallPrompt; changed(); });
  addEventListener("appinstalled", () => { installPrompt = undefined; changed(); });
}
export const installed = () => matchMedia("(display-mode: standalone)").matches || (navigator as { standalone?: boolean }).standalone === true;
export const isApple = () => /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
export const isAndroid = () => /Android/.test(navigator.userAgent);
export const canInstall = () => installPrompt !== undefined;
export async function install() { await installPrompt?.prompt(); if ((await installPrompt?.userChoice)?.outcome === "accepted") installPrompt = undefined; }

export const canNotify = () => "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
export const register = () => "serviceWorker" in navigator ? navigator.serviceWorker.register("/sw.js").catch(() => undefined) : Promise.resolve(undefined);

type Api = <T>(method: string, path: string, body?: unknown) => Promise<T>;
export async function subscription() {
  if (!canNotify() || Notification.permission !== "granted") return null;
  return (await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription()) ?? null;
}
async function send(api: Api, s: PushSubscription) {
  await api("POST", "/v1/me/devices", { endpoint: s.endpoint, p256dh: b64(s.getKey("p256dh")!), auth: b64(s.getKey("auth")!) });
}
/** Push services change addresses now and then, so say the current one at each sign-in. */
export async function refresh(api: Api) { const s = await subscription(); if (s) await send(api, s); }

export async function turnOn(api: Api) {
  // Ask first: Safari only allows the question directly after a tap.
  if (await Notification.requestPermission() !== "granted") throw new Error("Notifications are blocked for this app. Allow them in your phone's settings, then try again.");
  const { key } = await api<{ key: string }>("GET", "/v1/push-key");
  const reg = await navigator.serviceWorker.ready;
  const options = { userVisibleOnly: true, applicationServerKey: key };
  const s = await reg.pushManager.subscribe(options).catch(async () => {
    await (await reg.pushManager.getSubscription())?.unsubscribe(); // made with an older server key
    return reg.pushManager.subscribe(options);
  }).catch(() => { throw new Error("This browser could not turn on notifications. On a phone, use Safari on iPhone or Chrome on Android."); });
  await send(api, s);
  await api("POST", "/v1/me/devices/test", { endpoint: s.endpoint });
}
export async function turnOff(api: Api) {
  const s = await subscription();
  if (!s) return;
  await api("POST", "/v1/me/devices/remove", { endpoint: s.endpoint });
  await s.unsubscribe();
}
