/**
 * A padlock that needs two keys. Each approval turns one key, and the shackle
 * lifts only when both have turned. It draws only while something is changing,
 * and otherwise uses no power.
 */
import {
  NeutralToneMapping, BoxGeometry, CatmullRomCurve3, Color, CylinderGeometry, DirectionalLight, ExtrudeGeometry, Group, Mesh, MeshPhysicalMaterial,
  MeshStandardMaterial, Path, PCFSoftShadowMap, PerspectiveCamera, PlaneGeometry, PMREMGenerator, Scene, ShadowMaterial, Shape, TorusGeometry, TubeGeometry, Vector3, WebGLRenderer,
  type BufferGeometry, type Material, type Object3D,
} from "three";
import { RoomEnvironment } from "three/examples/jsm/environments/RoomEnvironment.js";

export interface View { /** 0 away, about .3 waiting in front, 1 turned. */ first: number; second: number; open: number; turn: number; tilt: number; scale: number; sway: number; nod: number }
const start: View = { first: 0, second: 0, open: 0, turn: -.5, tilt: .16, scale: 1, sway: 0, nod: 0 };
const smooth = (x: number) => { const t = Math.min(1, Math.max(0, x)); return t * t * (3 - 2 * t); };

const rounded = (w: number, h: number, r: number) => {
  const s = new Shape(), x = -w / 2, y = -h / 2;
  s.moveTo(x + r, y); s.lineTo(-x - r, y); s.absarc(-x - r, y + r, r, -Math.PI / 2, 0, false); s.lineTo(-x, -y - r); s.absarc(-x - r, -y - r, r, 0, Math.PI / 2, false);
  s.lineTo(x + r, -y); s.absarc(x + r, -y - r, r, Math.PI / 2, Math.PI, false); s.lineTo(x, y + r); s.absarc(x + r, y + r, r, Math.PI, Math.PI * 1.5, false);
  return s;
};

export class Lock {
  private gl: WebGLRenderer; private scene = new Scene(); private camera = new PerspectiveCamera(26, 1, .1, 60);
  private lock = new Group(); private shackle = new Group(); private keys: { group: Group; slot: Mesh; paint: Material[] }[] = [];
  private now = { ...start }; private to = { ...start };
  private frame = 0; private last = 0; private watch: ResizeObserver;
  private calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

  constructor(private canvas: HTMLCanvasElement, first: Partial<View>, bright: boolean) {
    Object.assign(this.now, first); Object.assign(this.to, first);
    const gl = this.gl = new WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: "low-power" });
    gl.toneMapping = NeutralToneMapping; gl.toneMappingExposure = 1.05; gl.shadowMap.enabled = true; gl.shadowMap.type = PCFSoftShadowMap;
    const light = new PMREMGenerator(gl), room = new RoomEnvironment(); this.scene.environment = light.fromScene(room, .03).texture; light.dispose(); room.dispose();
    this.scene.environmentIntensity = .85;
    const sun = new DirectionalLight(0xffffff, 2.6); sun.position.set(-4, 7, 6); sun.castShadow = true; sun.shadow.mapSize.set(2048, 2048); sun.shadow.radius = 7; sun.shadow.normalBias = .03;
    Object.assign(sun.shadow.camera, { left: -5, right: 5, top: 5, bottom: -5, near: 1, far: 20 });
    this.scene.add(sun, this.lock);
    this.build(bright);
    canvas.addEventListener("webglcontextrestored", this.wake);
    this.watch = new ResizeObserver(this.wake); this.watch.observe(canvas);
  }

  private add(to: Object3D, shape: BufferGeometry, paint: Material, x = 0, y = 0, z = 0) {
    const m = new Mesh(shape, paint); m.position.set(x, y, z); m.castShadow = m.receiveShadow = true; to.add(m); return m;
  }

  private build(bright: boolean) {
    const navy = 0x14234f, yellow = 0xffd21f, pale = 0xe4eff4;
    const paint = new MeshPhysicalMaterial({ color: bright ? navy : yellow, roughness: .38, metalness: bright ? .25 : .05, clearcoat: 1, clearcoatRoughness: .16 });
    const steel = new MeshStandardMaterial({ color: 0xd5dce2, metalness: 1, roughness: .17 }), brushed = new MeshStandardMaterial({ color: 0xb9c3cc, metalness: 1, roughness: .34 });
    const dark = new MeshStandardMaterial({ color: 0x0a1022, roughness: .7, metalness: .2 });

    const depth = .78, bevel = .13, tall = 2.3, top = tall / 2;
    const body = new ExtrudeGeometry(rounded(2.3, tall, .36), { depth, bevelEnabled: true, bevelSize: bevel, bevelThickness: bevel, bevelSegments: 8, curveSegments: 20 }); body.translate(0, 0, -depth / 2);
    this.add(this.lock, body, paint);
    const face = depth / 2 + bevel;

    // The shackle turns around its left leg once it is out of the body.
    const leg = .72, bend = .8, points: Vector3[] = [new Vector3(0, -.75, 0), new Vector3(0, -.2, 0), new Vector3(0, bend / 2, 0)];
    for (let i = 0; i <= 14; i++) { const a = Math.PI - Math.PI * i / 14; points.push(new Vector3(leg + leg * Math.cos(a), bend + leg * Math.sin(a) - .12, 0)); }
    points.push(new Vector3(leg * 2, bend / 2, 0), new Vector3(leg * 2, .02, 0));
    this.add(this.shackle, new TubeGeometry(new CatmullRomCurve3(points, false, "centripetal"), 120, .2, 28), steel);
    this.add(this.shackle, new CylinderGeometry(.2, .17, .06, 28), steel, leg * 2, -.01);
    this.shackle.position.set(-leg, top, 0); this.lock.add(this.shackle);
    for (const x of [-leg, leg]) { const ring = this.add(this.lock, new TorusGeometry(.245, .05, 14, 40), brushed, x, top + bevel, 0); ring.rotation.x = Math.PI / 2; this.add(this.lock, new CylinderGeometry(.235, .235, .02, 32), dark, x, top + bevel, 0); }

    [bright ? pale : navy, bright ? yellow : pale].forEach((colour, i) => {
      const x = 0, y = i ? -.56 : .56; // one above the other
      const plate = this.add(this.lock, new CylinderGeometry(.42, .45, .07, 48), brushed, x, y, face + .02); plate.rotation.x = Math.PI / 2;
      const barrel = this.add(this.lock, new CylinderGeometry(.27, .27, .05, 40), steel, x, y, face + .06); barrel.rotation.x = Math.PI / 2;
      const slot = this.add(this.lock, new BoxGeometry(.36, .085, .02), dark, x, y, face + .08);

      // A key drawn flat, with its blade along x, then pointed into the lock.
      const key = new Group(), flat = new Group(), head = new Shape(), hole = new Path();
      head.absarc(0, 0, .4, 0, Math.PI * 2, false); hole.absarc(-.17, 0, .17, 0, Math.PI * 2, true); head.holes.push(hole);
      const grip = new ExtrudeGeometry(head, { depth: .06, bevelEnabled: true, bevelSize: .04, bevelThickness: .04, bevelSegments: 5, curveSegments: 40 }); grip.translate(0, 0, -.03);
      const cover = new MeshPhysicalMaterial({ color: colour, roughness: .42, clearcoat: .6, clearcoatRoughness: .3, transparent: true }), metal = steel.clone(); metal.transparent = true;
      this.add(flat, grip, cover);
      const blade = new Shape(); blade.moveTo(.36, -.12); blade.lineTo(.36, .12); blade.lineTo(1.42, .12); blade.lineTo(1.52, .02); blade.lineTo(1.42, -.08);
      for (const [a, b] of [[1.34, -.02], [1.26, -.1], [1.16, 0], [1.06, -.11], [.98, -.03], [.88, -.12]] as const) blade.lineTo(a, b);
      blade.closePath();
      const cut = new ExtrudeGeometry(blade, { depth: .05, bevelEnabled: true, bevelSize: .008, bevelThickness: .008, bevelSegments: 1 }); cut.translate(0, 0, -.025);
      this.add(flat, cut, metal);
      flat.rotation.set(0, Math.PI / 2, 0); // blade along -z
      key.add(flat); key.position.set(x, y, 0); this.lock.add(key); this.keys.push({ group: key, slot, paint: [cover, metal] });
    });

    const floor = new Mesh(new PlaneGeometry(30, 30), new ShadowMaterial({ color: new Color(bright ? 0x6b4a00 : 0x040a1c), opacity: bright ? .42 : .6 }));
    floor.rotation.x = -Math.PI / 2; floor.position.y = -1.285; floor.receiveShadow = true; this.scene.add(floor);
  }

  aim(to: Partial<View>) { Object.assign(this.to, to); if (this.calm) Object.assign(this.now, this.to); this.wake(); }
  private wake = () => { if (!this.frame) { this.last = 0; this.frame = requestAnimationFrame(this.step); } };

  private step = (t: number) => {
    const dt = this.last ? Math.min(.05, (t - this.last) / 1000) : 0; this.last = t;
    let moving = false; const n = this.now;
    for (const k of Object.keys(n) as (keyof View)[]) {
      // The shackle waits for both keys, whatever it was asked to do.
      const goal = k === "open" && Math.min(n.first, n.second) < .97 ? 0 : this.to[k], gap = goal - n[k];
      if (Math.abs(gap) < .0005) { n[k] = goal; continue; }
      moving = true;
      n[k] += k === "first" || k === "second" ? Math.sign(gap) * Math.min(Math.abs(gap), dt * (gap > 0 ? .85 : 1.6)) : gap * (1 - Math.exp(-dt * (k === "open" ? 7 : 3.4)));
    }
    this.draw();
    this.frame = moving ? requestAnimationFrame(this.step) : 0;
  };

  private draw() {
    const { canvas: c, gl, now: n, camera } = this, w = c.clientWidth, h = c.clientHeight; if (!w || !h) return;
    gl.setPixelRatio(Math.min(devicePixelRatio || 1, 2)); gl.setSize(w, h, false);
    this.keys.forEach(({ group, slot, paint }, i) => {
      const p = i ? n.second : n.first, seen = smooth(p / .2);
      group.visible = p > .005; for (const m of paint) m.opacity = seen;
      group.position.z = 1.32 + 1.9 * (1 - smooth(p / .62)); // the blade is 1.5 long and ends inside the body
      const turned = Math.PI / 2 * smooth((p - .66) / .34); // goes in flat, turns upright
      group.rotation.z = turned - Math.PI / 2; slot.rotation.z = turned;
    });
    this.shackle.position.y = 1.15 + .45 * smooth(n.open * 1.6); this.shackle.rotation.y = .75 * smooth((n.open - .35) / .65);
    this.lock.rotation.set(0, n.turn + n.sway, 0);
    camera.aspect = w / h; const half = Math.tan(camera.fov * Math.PI / 360), far = Math.max(2.5 / half, 2.3 / half / camera.aspect) / n.scale, up = n.tilt + n.nod;
    camera.position.set(0, .9 + far * Math.sin(up), far * Math.cos(up)); camera.lookAt(0, .9, 0); camera.updateProjectionMatrix();
    gl.render(this.scene, camera);
  }

  end() {
    cancelAnimationFrame(this.frame); this.watch.disconnect(); this.canvas.removeEventListener("webglcontextrestored", this.wake);
    this.scene.traverse((o) => { if (o instanceof Mesh) { o.geometry.dispose(); (o.material as Material).dispose(); } });
    this.scene.environment?.dispose(); this.gl.dispose();
  }
}
