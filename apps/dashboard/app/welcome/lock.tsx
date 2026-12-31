"use client";
import { useEffect, useRef, useState } from "react";
import type { Lock, View } from "./scene";

/** The padlock with two keys. Give it where it should be; it moves there by itself. */
export function Padlock({ from, to, follow = false, bright = false }: { from: Partial<View>; to: Partial<View>; follow?: boolean; /** For a lock on a bright ground. */ bright?: boolean }) {
  const canvas = useRef<HTMLCanvasElement>(null), lock = useRef<Lock | null>(null);
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading");
  const first = useRef(from), key = JSON.stringify(to), latest = useRef(key); latest.current = key;
  useEffect(() => {
    let gone = false;
    // The 3D part loads after the words, so it never delays reading or signing in.
    import("./scene").then(({ Lock }) => {
      if (gone) return;
      lock.current = new Lock(canvas.current!, first.current, bright); lock.current.aim(JSON.parse(latest.current)); setState("ready");
    }).catch(() => { if (!gone) setState("failed"); });
    return () => { gone = true; lock.current?.end(); lock.current = null; };
  }, [bright]);
  useEffect(() => { lock.current?.aim(JSON.parse(key)); }, [key]);
  useEffect(() => {
    if (!follow || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const p = (e: PointerEvent) => lock.current?.aim({ sway: (e.clientX / innerWidth - .5) * .5, nod: (e.clientY / innerHeight - .5) * .12 });
    addEventListener("pointermove", p, { passive: true });
    return () => removeEventListener("pointermove", p);
  }, [follow]);
  // Without 3D graphics, a still picture of the same lock.
  if (state === "failed") return <img className="lock still" data-on="true" src={bright ? "/lock.webp" : "/lock-yellow.webp"} alt="" />;
  return <canvas ref={canvas} className="lock" data-on={state === "ready"} aria-hidden="true" />;
}
