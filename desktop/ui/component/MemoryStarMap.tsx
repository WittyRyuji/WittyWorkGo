import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { Minus, Plus, RotateCcw } from "lucide-react";
import type { LanguageCode, MemoryNoteItem } from "../bridge/types";

interface MemoryStarMapProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  notes: MemoryNoteItem[];
  selectedId: string | null;
  matchIds?: ReadonlySet<string> | null;
  onSelect: (id: string) => void;
}

type ColorBy = "kind" | "scope";

const KIND_COLOR: Record<MemoryNoteItem["kind"], string> = {
  preference: "#3B82F6",
  convention: "#10A37F",
  pitfall: "#A855F7",
};

const SCOPE_COLOR: Record<MemoryNoteItem["scope"], string> = {
  global: "#6366F1",
  project: "#0EA5E9",
};

type StarShape = "circle" | "star5" | "star6" | "cross4";

const STAR_SHAPES: StarShape[] = ["star5", "circle", "star6", "cross4"];

function drawPolygonStar(
  ctx: CanvasRenderingContext2D,
  cx: number,
  cy: number,
  spikes: number,
  outerR: number,
  innerR: number,
) {
  let rot = -Math.PI / 2;
  const step = Math.PI / spikes;
  ctx.beginPath();
  for (let i = 0; i < spikes * 2; i++) {
    const r = i % 2 === 0 ? outerR : innerR;
    const x = cx + Math.cos(rot) * r;
    const y = cy + Math.sin(rot) * r;
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
    rot += step;
  }
  ctx.closePath();
}

function makeCelestialStarTexture(hex: string, shape: StarShape): THREE.CanvasTexture {
  const size = 128;
  const c = document.createElement("canvas");
  c.width = size;
  c.height = size;
  const ctx = c.getContext("2d");
  if (ctx) {
    // Subtle luminous nebula halo
    const g = ctx.createRadialGradient(64, 64, 1, 64, 64, 58);
    g.addColorStop(0, "rgba(255,255,255,0.95)");
    g.addColorStop(0.24, hex);
    g.addColorStop(0.56, `${hex}55`);
    g.addColorStop(1, "rgba(0,0,0,0)");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, size, size);

    ctx.save();
    if (shape === "circle") {
      ctx.fillStyle = "#FFFFFFEB";
      ctx.beginPath();
      ctx.arc(64, 64, 14, 0, Math.PI * 2);
      ctx.fill();
      ctx.strokeStyle = `${hex}AA`;
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.arc(64, 64, 21, 0, Math.PI * 2);
      ctx.stroke();
    } else if (shape === "star5") {
      drawPolygonStar(ctx, 64, 64, 5, 28, 11.5);
      ctx.fillStyle = "#FFFFFFEA";
      ctx.fill();
    } else if (shape === "star6") {
      drawPolygonStar(ctx, 64, 64, 6, 26, 12.5);
      ctx.fillStyle = "#FFFFFFE6";
      ctx.fill();
    } else {
      // Gentle delicate 4-point celestial diamond spark (much finer, non-glaring)
      drawPolygonStar(ctx, 64, 64, 4, 29, 5.5);
      ctx.fillStyle = "rgba(255,255,255,0.72)";
      ctx.fill();
    }
    ctx.restore();
  }
  const tex = new THREE.CanvasTexture(c);
  tex.needsUpdate = true;
  return tex;
}

export function MemoryStarMap({
  lang,
  resolvedTheme,
  notes,
  selectedId,
  matchIds = null,
  onSelect,
}: MemoryStarMapProps) {
  const mountRef = useRef<HTMLDivElement>(null);
  const [colorBy, setColorBy] = useState<ColorBy>("kind");
  const [hoveredNote, setHoveredNote] = useState<MemoryNoteItem | null>(null);
  const [webglError, setWebglError] = useState(false);

  const cameraStateRef = useRef({
    theta: 0.42,
    phi: 1.24,
    radius: 13.5,
    targetTheta: 0.42,
    targetPhi: 1.24,
    targetRadius: 13.5,
  });

  const dragRef = useRef({ active: false, moved: false, sx: 0, sy: 0 });
  const propsRef = useRef({ notes, selectedId, matchIds, colorBy, resolvedTheme, onSelect });
  propsRef.current = { notes, selectedId, matchIds, colorBy, resolvedTheme, onSelect };
  const rebuildGraphRef = useRef<(() => void) | null>(null);

  const colorOf = (n: MemoryNoteItem, mode: ColorBy) =>
    mode === "kind" ? KIND_COLOR[n.kind] : SCOPE_COLOR[n.scope];

  useEffect(() => {
    const host = mountRef.current;
    if (!host) return;

    let renderer: THREE.WebGLRenderer | null = null;
    try {
      renderer = new THREE.WebGLRenderer({ alpha: true, antialias: true, powerPreference: "default" });
    } catch {
      setWebglError(true);
      return;
    }

    const width = Math.max(320, host.clientWidth);
    const height = Math.max(220, host.clientHeight);
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    renderer.setSize(width, height);
    host.appendChild(renderer.domElement);

    const scene = new THREE.Scene();
    const camera = new THREE.PerspectiveCamera(44, width / height, 0.1, 120);

    // 1. Background 3D Starfield Cloud (fine Archify pinpoint stars)
    const bgCount = 420;
    const bgPositions = new Float32Array(bgCount * 3);
    for (let i = 0; i < bgCount; i++) {
      const r = 16 + Math.random() * 26;
      const th = Math.random() * Math.PI * 2;
      const ph = Math.acos(2 * Math.random() - 1);
      bgPositions[i * 3] = r * Math.sin(ph) * Math.cos(th);
      bgPositions[i * 3 + 1] = r * Math.cos(ph);
      bgPositions[i * 3 + 2] = r * Math.sin(ph) * Math.sin(th);
    }
    const bgGeom = new THREE.BufferGeometry();
    bgGeom.setAttribute("position", new THREE.BufferAttribute(bgPositions, 3));
    const bgMat = new THREE.PointsMaterial({
      size: 0.085,
      color: 0xc7d2fe,
      transparent: true,
      opacity: 0.65,
    });
    const bgPoints = new THREE.Points(bgGeom, bgMat);
    scene.add(bgPoints);

    // 2. Astrolabe Orbital Rings in 3D
    const ringGroup = new THREE.Group();
    const staticDisposables: Array<{ dispose: () => void }> = [];
    const addOrbitRing = (r: number, rotX: number, rotZ: number, opacity: number) => {
      const pts: THREE.Vector3[] = [];
      for (let i = 0; i <= 96; i++) {
        const a = (i / 96) * Math.PI * 2;
        pts.push(new THREE.Vector3(Math.cos(a) * r, 0, Math.sin(a) * r));
      }
      const g = new THREE.BufferGeometry().setFromPoints(pts);
      const m = new THREE.LineBasicMaterial({
        color: 0x6c8ee8,
        transparent: true,
        opacity,
      });
      staticDisposables.push(g, m);
      const line = new THREE.Line(g, m);
      line.rotation.x = rotX;
      line.rotation.z = rotZ;
      ringGroup.add(line);
    };
    addOrbitRing(3.4, 0.28, -0.14, 0.34);
    addOrbitRing(6.2, -0.22, 0.18, 0.24);
    scene.add(ringGroup);

    // 3. Dynamic Constellation Group (rebuilt only when notes/colorBy/theme/selection change)
    const constellation = new THREE.Group();
    scene.add(constellation);
    const interactiveSprites: Array<{
      sprite: THREE.Sprite;
      note: MemoryNoteItem;
      baseScale: number;
      baseOpacity: number;
      phase: number;
      speed: number;
    }> = [];
    const disposables: Array<{ dispose: () => void }> = [];

    const rebuildGraph = () => {
      while (constellation.children.length > 0) {
        const child = constellation.children.pop()!;
        constellation.remove(child);
      }
      interactiveSprites.length = 0;
      disposables.forEach((d) => d.dispose());
      disposables.length = 0;

      const {
        notes: curNotes,
        selectedId: curSel,
        matchIds: curMatches,
        colorBy: curColorBy,
      } = propsRef.current;

      // Root Center Star (Archify compact Polaris pinpoint)
      const rootTex = makeCelestialStarTexture("#8FB0F7", "star6");
      const rootMat = new THREE.SpriteMaterial({ map: rootTex, transparent: true });
      const rootSprite = new THREE.Sprite(rootMat);
      rootSprite.scale.set(0.62, 0.62, 1);
      constellation.add(rootSprite);
      disposables.push(rootTex, rootMat);

      const hubs: Record<"global" | "project", THREE.Vector3> = {
        global: new THREE.Vector3(-3.2, 0.65, 0.9),
        project: new THREE.Vector3(3.2, -0.45, -0.8),
      };

      // Hub nodes + curved filaments from Root -> Hub
      (["global", "project"] as const).forEach((scopeKey) => {
        const pos = hubs[scopeKey];
        const tex = makeCelestialStarTexture(SCOPE_COLOR[scopeKey], "circle");
        const mat = new THREE.SpriteMaterial({ map: tex, transparent: true });
        const sp = new THREE.Sprite(mat);
        sp.position.copy(pos);
        sp.scale.set(0.4, 0.4, 1);
        constellation.add(sp);
        disposables.push(tex, mat);

        const curve = new THREE.QuadraticBezierCurve3(
          new THREE.Vector3(0, 0, 0),
          new THREE.Vector3(pos.x * 0.5, pos.y * 0.5 + 0.75, pos.z * 0.5),
          pos,
        );
        const lg = new THREE.BufferGeometry().setFromPoints(curve.getPoints(24));
        const lm = new THREE.LineBasicMaterial({
          color: 0x94a3b8,
          transparent: true,
          opacity: 0.45,
        });
        constellation.add(new THREE.Line(lg, lm));
        disposables.push(lg, lm);
      });

      // Note Stars distributed in 3D sphere offsets around their Scope Hub
      curNotes.forEach((note, idx) => {
        const hub = hubs[note.scope];
        const siblings = curNotes.filter((n) => n.scope === note.scope);
        const localIdx = siblings.findIndex((n) => n.id === note.id);
        const total = Math.max(1, siblings.length);
        const baseTheta = (localIdx / total) * Math.PI * 1.45 + (note.scope === "global" ? 1.8 : -0.7);
        const phiOffset = ((idx % 3) - 1) * 0.62;
        const r = 2.55 + (idx % 2) * 0.85;

        const starPos = new THREE.Vector3(
          hub.x + Math.cos(baseTheta) * r,
          hub.y + Math.sin(phiOffset) * 1.9,
          hub.z + Math.sin(baseTheta) * r,
        );

        const hex = colorOf(note, curColorBy);
        const isSelected = note.id === curSel;
        const dimmed = curMatches !== null && !curMatches.has(note.id);
        const shape = STAR_SHAPES[idx % STAR_SHAPES.length];

        const tex = makeCelestialStarTexture(hex, shape);
        const baseOpacity = dimmed ? 0.25 : 0.96;
        const mat = new THREE.SpriteMaterial({
          map: tex,
          transparent: true,
          opacity: baseOpacity,
        });
        const sp = new THREE.Sprite(mat);
        sp.position.copy(starPos);
        const baseScale = isSelected ? 0.58 : note.status === "pending" ? 0.46 : 0.36;
        sp.scale.set(baseScale, baseScale, 1);
        constellation.add(sp);
        interactiveSprites.push({
          sprite: sp,
          note,
          baseScale,
          baseOpacity,
          phase: idx * 1.47,
          speed: 1.9 + (idx % 3) * 0.65,
        });
        disposables.push(tex, mat);

        const curve = new THREE.QuadraticBezierCurve3(
          hub,
          new THREE.Vector3(
            (hub.x + starPos.x) * 0.5,
            (hub.y + starPos.y) * 0.5 + 0.55,
            (hub.z + starPos.z) * 0.5,
          ),
          starPos,
        );
        const lg = new THREE.BufferGeometry().setFromPoints(curve.getPoints(20));
        const lm = new THREE.LineBasicMaterial({
          color: new THREE.Color(hex),
          transparent: true,
          opacity: dimmed ? 0.1 : isSelected ? 0.72 : 0.28,
        });
        constellation.add(new THREE.Line(lg, lm));
        disposables.push(lg, lm);
      });
    };

    rebuildGraphRef.current = rebuildGraph;
    rebuildGraph();

    const raycaster = new THREE.Raycaster();
    const pointerNdc = new THREE.Vector2();

    const pickSprite = (clientX: number, clientY: number) => {
      const rect = renderer!.domElement.getBoundingClientRect();
      pointerNdc.x = ((clientX - rect.left) / rect.width) * 2 - 1;
      pointerNdc.y = -((clientY - rect.top) / rect.height) * 2 + 1;
      raycaster.setFromCamera(pointerNdc, camera);
      const hits = raycaster.intersectObjects(interactiveSprites.map((s) => s.sprite));
      if (!hits.length) return null;
      const matched = interactiveSprites.find((s) => s.sprite === hits[0].object);
      return matched?.note ?? null;
    };

    const onPointerMove = (e: PointerEvent) => {
      if (dragRef.current.active) {
        const dx = e.clientX - dragRef.current.sx;
        const dy = e.clientY - dragRef.current.sy;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) dragRef.current.moved = true;
        dragRef.current.sx = e.clientX;
        dragRef.current.sy = e.clientY;
        cameraStateRef.current.targetTheta -= dx * 0.0085;
        cameraStateRef.current.targetPhi = Math.max(
          0.45,
          Math.min(2.65, cameraStateRef.current.targetPhi - dy * 0.007),
        );
        return;
      }
      const hit = pickSprite(e.clientX, e.clientY);
      setHoveredNote(hit);
      renderer!.domElement.style.cursor = hit ? "pointer" : "grab";
    };

    const onPointerDown = (e: PointerEvent) => {
      dragRef.current = { active: true, moved: false, sx: e.clientX, sy: e.clientY };
    };

    const onPointerUp = (e: PointerEvent) => {
      if (dragRef.current.active && !dragRef.current.moved) {
        const hit = pickSprite(e.clientX, e.clientY);
        if (hit) propsRef.current.onSelect(hit.id);
      }
      dragRef.current.active = false;
    };

    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      cameraStateRef.current.targetRadius = Math.max(
        6.5,
        Math.min(22, cameraStateRef.current.targetRadius + e.deltaY * 0.01),
      );
    };

    const domEl = renderer.domElement;
    domEl.addEventListener("pointermove", onPointerMove);
    domEl.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("pointerup", onPointerUp);
    domEl.addEventListener("wheel", onWheel, { passive: false });

    const ro = new ResizeObserver(() => {
      if (!host || !renderer) return;
      const w = Math.max(320, host.clientWidth);
      const h = Math.max(220, host.clientHeight);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setSize(w, h);
    });
    ro.observe(host);

    let rafId = 0;
    const t0 = performance.now();
    const animate = () => {
      const elapsed = (performance.now() - t0) * 0.001;
      const cs = cameraStateRef.current;
      // Gentle idle 3D turntable drift when not dragging
      if (!dragRef.current.active) {
        cs.targetTheta += 0.0014;
      }
      cs.theta += (cs.targetTheta - cs.theta) * 0.1;
      cs.phi += (cs.targetPhi - cs.phi) * 0.1;
      cs.radius += (cs.targetRadius - cs.radius) * 0.12;

      camera.position.set(
        cs.radius * Math.sin(cs.phi) * Math.cos(cs.theta),
        cs.radius * Math.cos(cs.phi),
        cs.radius * Math.sin(cs.phi) * Math.sin(cs.theta),
      );
      camera.lookAt(0, 0, 0);

      ringGroup.rotation.y += 0.0012;
      bgPoints.rotation.y -= 0.0005;
      // Soft celestial twinkling across Memory stars & cosmic background dust (#8)
      bgMat.opacity = 0.52 + 0.28 * Math.sin(elapsed * 1.45);
      for (const item of interactiveSprites) {
        const wave = Math.sin(elapsed * item.speed + item.phase);
        item.sprite.material.opacity = item.baseOpacity * (0.64 + 0.36 * wave);
        const s = item.baseScale * (0.91 + 0.13 * wave);
        item.sprite.scale.set(s, s, 1);
      }

      renderer!.render(scene, camera);
      rafId = requestAnimationFrame(animate);
    };
    rafId = requestAnimationFrame(animate);

    return () => {
      rebuildGraphRef.current = null;
      cancelAnimationFrame(rafId);
      ro.disconnect();
      domEl.removeEventListener("pointermove", onPointerMove);
      domEl.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("pointerup", onPointerUp);
      domEl.removeEventListener("wheel", onWheel);
      disposables.forEach((d) => d.dispose());
      staticDisposables.forEach((d) => d.dispose());
      bgGeom.dispose();
      bgMat.dispose();
      renderer?.dispose();
      renderer?.forceContextLoss();
      if (domEl.parentNode === host) host.removeChild(domEl);
    };
  }, []);

  // Update constellation geometry/highlights cleanly without recreating the WebGL context.
  useEffect(() => {
    rebuildGraphRef.current?.();
  }, [notes, selectedId, matchIds, colorBy, resolvedTheme]);

  const legend =
    colorBy === "kind"
      ? [
          { label: lang === "zh-CN" ? "偏好" : "Preference", color: KIND_COLOR.preference },
          { label: lang === "zh-CN" ? "约定" : "Convention", color: KIND_COLOR.convention },
          { label: lang === "zh-CN" ? "排坑" : "Pitfall", color: KIND_COLOR.pitfall },
        ]
      : [
          { label: lang === "zh-CN" ? "全局" : "Global", color: SCOPE_COLOR.global },
          { label: lang === "zh-CN" ? "项目" : "Project", color: SCOPE_COLOR.project },
        ];

  return (
    <div
      className="relative mb-4 overflow-hidden rounded-[11px] border select-none"
      style={{
        height: 292,
        borderColor: "rgba(130, 160, 255, 0.22)",
        background:
          "radial-gradient(ellipse 84% 78% at 50% 48%, #0C1328 0%, #050814 66%, #020308 100%)",
      }}
    >
      {/* Top-Left Title + Color-By Switch */}
      <div className="absolute top-2.5 left-3 z-10 flex items-center gap-2">
        <span
          className="font-code rounded-full border px-2.5 py-0.5 text-[10.5px] font-semibold"
          style={{
            background: "rgba(8, 12, 24, 0.72)",
            borderColor: "rgba(255, 255, 255, 0.14)",
            color: "#E8EEFA",
            backdropFilter: "blur(8px)",
          }}
        >
          ✦ 3D {lang === "zh-CN" ? "记忆星图" : "Memory Star Map"} · {notes.length}
        </span>

        <div
          className="inline-flex rounded-full border p-0.5 text-[10.5px]"
          style={{
            background: "rgba(8, 12, 24, 0.72)",
            borderColor: "rgba(255, 255, 255, 0.14)",
            backdropFilter: "blur(8px)",
          }}
        >
          {(["kind", "scope"] as const).map((mode) => (
            <button
              key={mode}
              type="button"
              onClick={() => setColorBy(mode)}
              className="cursor-pointer rounded-full px-2 py-0.5 font-medium transition-colors"
              style={{
                background: colorBy === mode ? "var(--accent)" : "transparent",
                color: colorBy === mode ? "#FFFFFF" : "#A7B4CE",
              }}
            >
              {mode === "kind"
                ? lang === "zh-CN"
                  ? "按类型"
                  : "By Kind"
                : lang === "zh-CN"
                  ? "按范围"
                  : "By Scope"}
            </button>
          ))}
        </div>
      </div>

      {/* Top-Right 3D Camera Controls */}
      <div
        className="absolute top-2.5 right-3 z-10 flex items-center gap-1 rounded-[7px] border p-0.5"
        style={{
          background: "rgba(8, 12, 24, 0.72)",
          borderColor: "rgba(255, 255, 255, 0.14)",
          backdropFilter: "blur(8px)",
        }}
      >
        <button
          type="button"
          title="Zoom in"
          onClick={() => {
            cameraStateRef.current.targetRadius = Math.max(
              6.5,
              cameraStateRef.current.targetRadius - 2.2,
            );
          }}
          className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
          style={{ color: "#C5D0E6" }}
        >
          <Plus className="h-3.5 w-3.5" />
        </button>
        <button
          type="button"
          title="Reset 3D orbit"
          onClick={() => {
            cameraStateRef.current.targetTheta = 0.42;
            cameraStateRef.current.targetPhi = 1.24;
            cameraStateRef.current.targetRadius = 13.5;
          }}
          className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
          style={{ color: "#C5D0E6" }}
        >
          <RotateCcw className="h-3 w-3" />
        </button>
        <button
          type="button"
          title="Zoom out"
          onClick={() => {
            cameraStateRef.current.targetRadius = Math.min(
              22,
              cameraStateRef.current.targetRadius + 2.2,
            );
          }}
          className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
          style={{ color: "#C5D0E6" }}
        >
          <Minus className="h-3.5 w-3.5" />
        </button>
      </div>

      {/* Bottom-Left Legend */}
      <div
        className="absolute bottom-2.5 left-3 z-10 flex items-center gap-3 rounded-full border px-2.5 py-1 text-[10.5px]"
        style={{
          background: "rgba(8, 12, 24, 0.72)",
          borderColor: "rgba(255, 255, 255, 0.14)",
          color: "#C5D0E6",
          backdropFilter: "blur(8px)",
        }}
      >
        {legend.map((it) => (
          <span key={it.label} className="inline-flex items-center gap-1.5">
            <span className="h-2 w-2 rounded-full" style={{ background: it.color }} />
            <span>{it.label}</span>
          </span>
        ))}
        <span style={{ color: "#7B89A6" }}>· 3D Drag / Wheel</span>
      </div>

      {/* Bottom-Right Raycast Hover Card */}
      {hoveredNote && (
        <div
          className="pointer-events-none absolute right-3 bottom-2.5 z-10 max-w-[260px] rounded-[9px] border px-3 py-2"
          style={{
            background: "var(--bg-card)",
            borderColor: "var(--border-strong)",
            boxShadow: "var(--shadow-card)",
            backdropFilter: "blur(12px)",
          }}
        >
          <div className="truncate text-[11.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
            {hoveredNote.title}
          </div>
          <div className="mt-0.5 line-clamp-2 text-[10.5px] leading-snug" style={{ color: "var(--text-secondary)" }}>
            {hoveredNote.content}
          </div>
        </div>
      )}

      {/* Three.js WebGL Mount */}
      {webglError ? (
        <div className="flex h-full w-full items-center justify-center text-[12px]" style={{ color: "var(--text-faint)" }}>
          3D WebGL context unavailable
        </div>
      ) : (
        <div ref={mountRef} className="h-full w-full" aria-label="Three.js 3D Memory Star Map" />
      )}
    </div>
  );
}
