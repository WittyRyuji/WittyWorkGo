import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { AnimatePresence, motion } from "motion/react";
import { Maximize2 } from "lucide-react";
import { resolveAssetUrl } from "../bridge/events";
import type { AgentSeat, LanguageCode } from "../bridge/types";
import { SubAgentAvatar } from "./AnimeSilhouetteAvatar";
import { IrisLivePortrait } from "./IrisLivePortrait";
import { IrisDepthOrbit, type OrbitSatelliteSpec } from "./IrisDepthOrbit";
import { AvatarLightRing } from "./AvatarLightRing";

export interface TeamGroupBucket {
  id: string;
  label: string;
  accent: string;
  members: AgentSeat[];
  status: "running" | "asking" | "error" | "idle";
}

interface SessionAgentFlowProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  mainAgent: AgentSeat;
  groups: TeamGroupBucket[];
  focusedAgentId: string;
  onFocusAgent: (id: string) => void;
}

const NODE_W = 112;
const MAIN_NODE_W = 132;
const PORTRAIT_SIZE = 54;
const GROUP_PORTRAIT_SIZE = 62;
const MAIN_PORTRAIT_SIZE = 96;
const PORTRAIT_ROW_H = 82;
const CAPTION_ROW_H = 98;
const GROUP_ROW_H = 88;
const MAIN_ROW_H = 144;
const COL1_X = 158;
const COL2_X = 304;
const MEMBER_STEP = 104;
const BRANCH_STEP = 112;
const SPARK_SPACING = 57;
const SPARK_PERIOD_MS = 540;

const FLOW_SPRING = {
  type: "spring" as const,
  stiffness: 420,
  damping: 34,
  mass: 0.8,
};

type FlowStatus = "working" | "asking" | "error" | "idle";

interface Placement {
  id: string;
  x: number;
  y: number;
  height: number;
  nodeW: number;
  portraitSize: number;
}

type TreeNode =
  | (Placement & { kind: "nest"; group: TeamGroupBucket; expanded: boolean; flowStatus: FlowStatus })
  | (Placement & {
      kind: "expert";
      agent: AgentSeat;
      caption: string;
      accent: string;
      flowStatus: FlowStatus;
      parentPos?: { x: number; y: number };
      isGroupChild: boolean;
    });

interface RawEdge {
  id: string;
  source: string;
  target: string;
  status: FlowStatus;
  color: string;
  isGroupEdge: boolean;
}

interface FlowRoute {
  path: string;
  spur: boolean;
  trunkStem?: string;
  trunkSpine?: string;
  length: number;
  endX: number;
  endY: number;
  signal?: { path: string; prefix: number };
}

function toFlowStatus(status: AgentSeat["status"] | TeamGroupBucket["status"]): FlowStatus {
  if (status === "error") return "error";
  if (status === "asking") return "asking";
  if (status === "running") return "working";
  return "idle";
}

function statusRingColor(status: FlowStatus, groupAccent: string, isDark: boolean): string {
  if (status === "error") return "#D13B4B";
  if (status === "asking") return "#F59E0B";
  if (status === "working") return groupAccent;
  return isDark ? "#475569" : "#CBD5E1";
}

function statusRingPeak(status: FlowStatus, groupAccent: string): string {
  if (status === "error") return "#FDA4AF";
  if (status === "asking") return "#FDE68A";
  if (groupAccent === "#10A37F") return "#6EE7B7";
  if (groupAccent === "#7C3AED") return "#C4B5FD";
  if (groupAccent === "#0E7C7B") return "#5EEAD4";
  return "#93C5FD";
}

/**
 * Single-stem orthogonal bus routing with constant SVG command counts so Framer Motion
 * can morph `d` smoothly at 60fps while nodes glide vertically on expand/collapse.
 * 单主干正交总线布线（固定 SVG 路径指令数，支持分组展开/收起时连线随节点丝滑变形）。
 */
function routeEdges(edges: RawEdge[], placements: Placement[]) {
  const byId = new Map(placements.map((node) => [node.id, node]));
  const bySource = new Map<string, RawEdge[]>();
  for (const edge of edges) {
    const list = bySource.get(edge.source);
    if (list) list.push(edge);
    else bySource.set(edge.source, [edge]);
  }

  const centerY = (node: Placement) => node.y + node.portraitSize / 2;
  const routes = new Map<string, FlowRoute>();

  for (const [sourceId, siblings] of bySource) {
    const source = byId.get(sourceId);
    if (!source || siblings.length === 0) continue;

    const startX = source.x + (source.nodeW + source.portraitSize) / 2;
    const aims = siblings
      .map((edge) => {
        const target = byId.get(edge.target)!;
        return {
          edge,
          endX: target.x + (target.nodeW - target.portraitSize) / 2,
          endY: Math.round(centerY(target)),
        };
      })
      .sort((a, b) => a.endY - b.endY);

    const minEndX = Math.min(...aims.map((a) => a.endX));
    const axis = Math.round((startX + minEndX) / 2);
    const midY = Math.round(centerY(source));

    const minY = Math.min(midY, ...aims.map((a) => a.endY));
    const maxY = Math.max(midY, ...aims.map((a) => a.endY));
    const single = aims.length === 1;
    const stemPath = single ? undefined : `M${startX} ${midY} L${axis} ${midY}`;
    const spinePath = single ? undefined : `M${axis} ${minY} L${axis} ${maxY}`;

    const live = aims.filter(({ edge }) => edge.status === "working");
    const leadId = live[0]?.edge.id;

    for (let i = 0; i < aims.length; i++) {
      const { edge, endX, endY } = aims[i];
      // Keep constant 4-point / 3-point command structure even when endY === midY for smooth d morphing
      const fullPath = `M${startX} ${midY} L${axis} ${midY} L${axis} ${endY} L${endX} ${endY}`;
      const legFromStem = `M${axis} ${midY} L${axis} ${endY} L${endX} ${endY}`;
      const horizontalTap = `M${axis} ${endY} L${axis} ${endY} L${endX} ${endY}`;

      routes.set(edge.id, {
        path: single ? fullPath : edge.status === "idle" ? horizontalTap : legFromStem,
        spur: !single,
        trunkStem: !single && i === aims.length - 1 ? stemPath : undefined,
        trunkSpine: !single && i === aims.length - 1 ? spinePath : undefined,
        length: endX - startX + Math.abs(endY - midY),
        endX,
        endY,
        signal:
          edge.status === "working"
            ? {
                path: edge.id === leadId ? fullPath : legFromStem,
                prefix: edge.id === leadId ? 0 : axis - startX,
              }
            : undefined,
      });
    }
  }

  return edges.map((edge) => ({ ...edge, route: routes.get(edge.id)! }));
}

function buildTree(
  mainAgent: AgentSeat,
  groups: readonly TeamGroupBucket[],
  expanded: ReadonlySet<string>,
  rootExpanded = true,
) {
  const nodes: TreeNode[] = [];
  const edges: RawEdge[] = [];

  const connect = (
    source: string,
    target: string,
    status: FlowStatus,
    color: string,
    isGroupEdge: boolean,
  ) => {
    edges.push({ id: target, source, target, status, color, isGroupEdge });
  };

  const addExpert = (
    agent: AgentSeat,
    source: string,
    x: number,
    y: number,
    caption: string,
    accent: string,
    parentPos?: { x: number; y: number },
  ) => {
    const id = `expert:${agent.id}`;
    const flowStatus = toFlowStatus(agent.status);
    nodes.push({
      kind: "expert",
      agent,
      caption,
      accent,
      flowStatus,
      id,
      x,
      y,
      height: caption ? CAPTION_ROW_H : PORTRAIT_ROW_H,
      nodeW: NODE_W,
      portraitSize: PORTRAIT_SIZE,
      parentPos,
      isGroupChild: Boolean(parentPos),
    });
    connect(source, id, flowStatus, accent, Boolean(parentPos));
  };

  let firstY = 0;
  if (rootExpanded) {
    for (const group of groups) {
      if (group.members.length === 1) {
        const solo = group.members[0];
        const soloCaption =
          solo.activity && solo.activity !== "Idle" && solo.activity !== "Standby"
            ? solo.activity
            : solo.model;
        addExpert(solo, "team-main", COL1_X, firstY, soloCaption, group.accent);
        firstY += BRANCH_STEP;
      } else if (group.members.length > 1) {
        const open = expanded.has(group.id);
        const span = open ? (group.members.length - 1) * MEMBER_STEP : 0;
        const flowStatus = toFlowStatus(group.status);
        const nestY = firstY + span / 2;
        nodes.push({
          kind: "nest",
          group,
          expanded: open,
          flowStatus,
          id: group.id,
          x: COL1_X,
          y: nestY,
          height: GROUP_ROW_H,
          nodeW: NODE_W,
          portraitSize: GROUP_PORTRAIT_SIZE,
        });
        connect("team-main", group.id, flowStatus, group.accent, false);
        if (open) {
          group.members.forEach((ag, idx) => {
            const memberCaption =
              ag.activity && ag.activity !== "Idle" ? ag.activity : ag.model;
            addExpert(ag, group.id, COL2_X, firstY + idx * MEMBER_STEP, memberCaption, group.accent, {
              x: COL1_X,
              y: nestY,
            });
          });
        }
        firstY += span + BRANCH_STEP;
      }
    }
  }

  const col1Centers = nodes
    .filter((n) => n.x === COL1_X)
    .map((n) => n.y + n.portraitSize / 2);
  const midTargetY =
    col1Centers.length > 0
      ? (Math.min(...col1Centers) + Math.max(...col1Centers)) / 2
      : MAIN_PORTRAIT_SIZE / 2;

  const mainPlacement: Placement = {
    id: "team-main",
    x: 0,
    y: Math.max(0, Math.round(midTargetY - MAIN_PORTRAIT_SIZE / 2)),
    height: rootExpanded ? MAIN_ROW_H : MAIN_PORTRAIT_SIZE,
    nodeW: MAIN_NODE_W,
    portraitSize: MAIN_PORTRAIT_SIZE,
  };

  let width = MAIN_NODE_W;
  let height = mainPlacement.y + mainPlacement.height;
  for (const n of nodes) {
    width = Math.max(width, n.x + n.nodeW);
    height = Math.max(height, n.y + n.height);
  }

  return {
    main: mainPlacement,
    mainStatus: toFlowStatus(mainAgent.status),
    nodes,
    edges: routeEdges(edges, [mainPlacement, ...nodes]),
    bounds: { width, height },
  };
}

/**
 * Left-to-right expandable team orchestration flow with locked-scale smooth spring animations,
 * double-click Main toggle-all, single-stem orthogonal routing, and circular orbital rings.
 * 左向右可扩展团队编排流图：锁定画布缩放不抖动、双击 Main 一键收起/恢复全部分组、丝滑弹簧展开与正圆弧光。
 */
export function SessionAgentFlow({
  lang,
  resolvedTheme,
  mainAgent,
  groups,
  focusedAgentId,
  onFocusAgent,
}: SessionAgentFlowProps) {
  const isDark = resolvedTheme === "dark";
  const containerRef = useRef<HTMLDivElement>(null);
  const [boxSize, setBoxSize] = useState({ w: 390, h: 330 });
  const [rootExpanded, setRootExpanded] = useState<boolean>(true);
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set(["coders"]));
  const [userZoom, setUserZoom] = useState<number>(1);
  const [pan, setPan] = useState<{ x: number; y: number }>({ x: 0, y: 0 });
  const [isDragging, setIsDragging] = useState(false);
  const dragRef = useRef<{ pointerId: number; startX: number; startY: number; origX: number; origY: number } | null>(
    null,
  );

  const multiGroupIds = useMemo(
    () => groups.filter((g) => g.members.length > 1).map((g) => g.id),
    [groups],
  );

  const orbitSatellites = useMemo<OrbitSatelliteSpec[]>(
    () =>
      groups.map((grp) => ({
        id: grp.id,
        color:
          grp.status === "error"
            ? "#D13B4B"
            : grp.status === "asking"
              ? "#F59E0B"
              : grp.status === "running"
                ? grp.accent
                : isDark
                  ? "#94A3B8"
                  : "#64748B",
        active: grp.status !== "idle",
        alert: grp.status === "error" ? "error" : grp.status === "asking" ? "asking" : undefined,
      })),
    [groups, isDark],
  );

  useEffect(() => {
    setExpanded((prev) => {
      const valid = new Set(multiGroupIds.filter((id) => prev.has(id)));
      return valid.size === prev.size ? prev : valid;
    });
  }, [multiGroupIds]);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => {
      if (el.clientWidth > 0 && el.clientHeight > 0) {
        setBoxSize({ w: el.clientWidth, h: el.clientHeight });
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Compute maximum all-expanded reference bounds so `fitScale` NEVER jumps when expanding/collapsing groups or root!
  const fullBounds = useMemo(() => {
    const allOpen = new Set(multiGroupIds);
    return buildTree(mainAgent, groups, allOpen, true).bounds;
  }, [mainAgent, groups, multiGroupIds]);

  const tree = useMemo(
    () => buildTree(mainAgent, groups, expanded, rootExpanded),
    [mainAgent, groups, expanded, rootExpanded],
  );

  // Locked constant fit scale when expanded (zero zoom jump on single-group clicks!),
  // and generous showcase scale when deliberately double-clicked into solo Iris + 3D orbit mode.
  const fitScale = Math.min(
    1,
    Math.max(0.42, (boxSize.w - 28) / Math.max(1, fullBounds.width)),
    Math.max(0.42, (boxSize.h - 28) / Math.max(1, fullBounds.height)),
  );
  const soloScale = Math.min(
    1.42,
    Math.max(1, (boxSize.w - 44) / 248),
    Math.max(1, (boxSize.h - 44) / 248),
  );
  const effectiveScale = (rootExpanded ? fitScale : soloScale) * userZoom;

  // Base centered coordinates (smoothly animated on expand/collapse); user drag `pan` applies 1:1 directly with 0ms lag!
  const baseOffsetX = rootExpanded
    ? Math.max(12, (boxSize.w - fullBounds.width * effectiveScale) / 2)
    : (boxSize.w - MAIN_NODE_W * effectiveScale) / 2;
  const baseOffsetY = rootExpanded
    ? Math.max(14, (boxSize.h - tree.bounds.height * effectiveScale) / 2)
    : (boxSize.h - MAIN_PORTRAIT_SIZE * effectiveScale) / 2;
  const isCustomViewport = Math.abs(userZoom - 1) > 0.02 || Math.abs(pan.x) > 2 || Math.abs(pan.y) > 2;

  const toggleGroup = (groupId: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(groupId)) next.add(groupId);
      return next;
    });
  };

  // Double-click Main: collapse the ENTIRE downstream Agents Team (Column 1 groups + Column 2 members) into Main;
  // double-click again to smoothly restore the full tree with previous group states intact!
  const handleMainDoubleClick = () => {
    setRootExpanded((prev) => !prev);
  };

  const endDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (dragRef.current && dragRef.current.pointerId === e.pointerId) {
      try {
        e.currentTarget.releasePointerCapture(e.pointerId);
      } catch {
        // Ignore if already released
      }
      dragRef.current = null;
      setIsDragging(false);
    }
  };

  const dotBg = isDark ? "rgba(148, 163, 184, 0.14)" : "rgba(15, 23, 42, 0.10)";
  const idleWire = isDark ? "rgba(148, 163, 184, 0.28)" : "rgba(148, 163, 184, 0.55)";

  return (
    <div
      ref={containerRef}
      role="region"
      aria-label={lang === "zh-CN" ? "团队编排树" : "Team Orchestration Flow"}
      className="relative h-full min-h-0 w-full flex-1 overflow-hidden rounded-[11px] border select-none"
      style={{
        backgroundColor: "var(--bg-card)",
        backgroundImage: `radial-gradient(${dotBg} 1px, transparent 1px)`,
        backgroundSize: "16px 16px",
        backgroundPosition: `${pan.x}px ${pan.y}px`,
        borderColor: "var(--border-strong)",
        boxShadow: "var(--shadow-card)",
        cursor: isDragging ? "grabbing" : "grab",
        touchAction: "none",
        ["--flow-spark-spacing" as string]: `${SPARK_SPACING}px`,
        ["--flow-spark-period" as string]: `${SPARK_PERIOD_MS}ms`,
      }}
      onPointerDown={(e) => {
        if (e.button !== 0 && e.button !== 1) return;
        if ((e.target as HTMLElement).closest("button")) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        dragRef.current = {
          pointerId: e.pointerId,
          startX: e.clientX,
          startY: e.clientY,
          origX: pan.x,
          origY: pan.y,
        };
        setIsDragging(true);
      }}
      onPointerMove={(e) => {
        if (!dragRef.current || dragRef.current.pointerId !== e.pointerId) return;
        setPan({
          x: dragRef.current.origX + (e.clientX - dragRef.current.startX),
          y: dragRef.current.origY + (e.clientY - dragRef.current.startY),
        });
      }}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onWheel={(e) => {
        if (Math.abs(e.deltaY) < 1) return;
        setUserZoom((z) =>
          Math.max(
            0.55,
            Math.min(3.2, Number((z * (e.deltaY < 0 ? 1.12 : 0.89)).toFixed(2))),
          ),
        );
      }}
    >
      {/* Subtle top-left helper / reset fit */}
      <div className="pointer-events-none absolute top-2 left-2.5 z-20 flex items-center gap-1.5">
        <span
          className="font-code rounded border px-1.5 py-0.5 text-[9.5px]"
          style={{
            background: isDark ? "rgba(20, 22, 29, 0.85)" : "rgba(255, 255, 255, 0.88)",
            borderColor: "var(--border)",
            color: "var(--text-faint)",
          }}
        >
          {groups.length}{" "}
          {lang === "zh-CN"
            ? `团队 · 双击 ${mainAgent.name || "Iris"} 折叠/展开全部`
            : `teams · double-click ${mainAgent.name || "Iris"} to toggle all`}
        </span>
        {isCustomViewport && (
          <button
            type="button"
            onClick={() => {
              setUserZoom(1);
              setPan({ x: 0, y: 0 });
            }}
            className="calm-ctl pointer-events-auto inline-flex cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[9.5px] font-medium"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            <Maximize2 className="h-2.5 w-2.5" />
            <span>{lang === "zh-CN" ? "全图" : "Fit"}</span>
          </button>
        )}
      </div>

      {/* Outer Pan Layer: 0ms lag 1:1 GPU translation directly glued to pointer tip */}
      <div
        className="absolute inset-0"
        style={{
          transform: `translate3d(${pan.x}px, ${pan.y}px, 0)`,
          willChange: isDragging ? "transform" : undefined,
        }}
      >
      {/* Inner Layout Layer: Locked Constant Scale + Smooth Spring Auto-Centering */}
      <motion.div
        className="absolute top-0 left-0 origin-top-left"
        initial={{
          x: baseOffsetX,
          y: baseOffsetY,
          scale: effectiveScale,
        }}
        animate={{
          x: baseOffsetX,
          y: baseOffsetY,
          scale: effectiveScale,
        }}
        transition={FLOW_SPRING}
        style={{
          width: `${fullBounds.width}px`,
          height: `${fullBounds.height}px`,
        }}
      >
        {/* SVG Single-Stem Orthogonal Circuit & Spark Layer (glides in sync with nodes) */}
        <svg
          width={fullBounds.width}
          height={fullBounds.height}
          viewBox={`0 0 ${fullBounds.width} ${fullBounds.height}`}
          className="pointer-events-none absolute inset-0 overflow-visible"
          aria-hidden="true"
        >
          {/* Pass 1: Shared neutral base stems & spines */}
          <AnimatePresence initial={false}>
            {tree.edges.map((edge) =>
              edge.route.trunkStem || edge.route.trunkSpine ? (
                <motion.g
                  key={`trunk-${edge.source}`}
                  initial={{ opacity: 0 }}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: 0.18 }}
                >
                  {edge.route.trunkStem && (
                    <motion.path
                      d={edge.route.trunkStem}
                      initial={{ d: edge.route.trunkStem }}
                      animate={{ d: edge.route.trunkStem }}
                      transition={FLOW_SPRING}
                      fill="none"
                      stroke={idleWire}
                      strokeWidth="1.5"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    />
                  )}
                  {edge.route.trunkSpine && (
                    <motion.path
                      d={edge.route.trunkSpine}
                      initial={{ d: edge.route.trunkSpine }}
                      animate={{ d: edge.route.trunkSpine }}
                      transition={FLOW_SPRING}
                      fill="none"
                      stroke={idleWire}
                      strokeWidth="1.5"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    />
                  )}
                </motion.g>
              ) : null,
            )}
          </AnimatePresence>

          {/* Pass 2: Individual branch strokes & live electric sparks */}
          <AnimatePresence initial={false}>
            {tree.edges.map((edge) => {
              const { path, endX, endY, signal } = edge.route;
              const liveColor =
                edge.status === "error"
                  ? "#D13B4B"
                  : edge.status === "asking"
                    ? "#F59E0B"
                    : edge.status === "working"
                      ? edge.color
                      : idleWire;
              const strokeOpacity =
                edge.status === "idle" ? 0.72 : edge.status === "working" ? 0.45 : 0.78;
              return (
                <motion.g
                  key={edge.id}
                  initial={edge.isGroupEdge ? { opacity: 0 } : false}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
                >
                  <motion.path
                    d={path}
                    initial={edge.isGroupEdge ? { d: path, pathLength: 0 } : { d: path, pathLength: 1 }}
                    animate={{ d: path, pathLength: 1 }}
                    exit={edge.isGroupEdge ? { pathLength: 0 } : undefined}
                    transition={
                      edge.isGroupEdge
                        ? {
                            d: FLOW_SPRING,
                            pathLength: { duration: 0.24, ease: [0.22, 1, 0.36, 1] },
                          }
                        : FLOW_SPRING
                    }
                    fill="none"
                    stroke={edge.status === "idle" ? idleWire : liveColor}
                    strokeOpacity={strokeOpacity}
                    strokeWidth="1.5"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    className={edge.status === "asking" ? "agent-flow-asking-wire" : undefined}
                  />
                  {signal && (
                    <g
                      className="agent-flow-signal"
                      style={
                        {
                          ["--spark-phase" as string]: `${signal.prefix % SPARK_SPACING}px`,
                          stroke: liveColor,
                        } as CSSProperties
                      }
                    >
                      <motion.path
                        d={signal.path}
                        initial={{ d: signal.path }}
                        animate={{ d: signal.path }}
                        transition={FLOW_SPRING}
                        className="agent-flow-trail"
                      />
                      <motion.path
                        d={signal.path}
                        initial={{ d: signal.path }}
                        animate={{ d: signal.path }}
                        transition={FLOW_SPRING}
                        className="agent-flow-particle-core"
                      />
                      <motion.circle
                        cx={endX}
                        cy={endY}
                        initial={{ cx: endX, cy: endY }}
                        animate={{ cx: endX, cy: endY }}
                        transition={FLOW_SPRING}
                        r={2.8}
                        className="agent-flow-arrival"
                      />
                    </g>
                  )}
                </motion.g>
              );
            })}
          </AnimatePresence>
        </svg>

        {/* Hero Main Orchestrator Root Node (Double-click to collapse/restore all teams; stationary L2D portrait + 3D depth orbit) */}
        {(() => {
          const selected = focusedAgentId === mainAgent.id;
          const showMetaCard = rootExpanded;
          const ringColor = statusRingColor(tree.mainStatus, "#1A73E8", isDark);
          const ringPeak = statusRingPeak(tree.mainStatus, "#1A73E8");
          const isIrisPortrait =
            !mainAgent.pack.avatarUrl || mainAgent.pack.avatarUrl.includes("iris_closeup");
          const baseSrc = isIrisPortrait ? "./image/iris_pose_poised.png" : mainAgent.pack.avatarUrl;
          const blinkSrc = isIrisPortrait ? "./image/iris_pose_poised_blink.png" : undefined;
          const happySrc = isIrisPortrait ? "./image/iris_pose_poised_happy.png" : undefined;
          const laughSrc = isIrisPortrait ? "./image/iris_pose_poised_laugh.png" : undefined;
          const winkSrc = isIrisPortrait ? "./image/iris_pose_poised_wink.png" : undefined;
          return (
            <motion.button
              type="button"
              data-iris-root="true"
              data-root-expanded={rootExpanded ? "true" : "false"}
              aria-label={`${mainAgent.name} (${mainAgent.model})`}
              onClick={() => onFocusAgent(mainAgent.id)}
              onDoubleClick={handleMainDoubleClick}
              title={
                lang === "zh-CN"
                  ? "单击查看主控 · 双击一键收起/展开所有分组"
                  : "Click to focus · Double-click to collapse/expand all groups"
              }
              initial={{ x: tree.main.x, y: tree.main.y, scale: 1 }}
              animate={{ x: tree.main.x, y: tree.main.y, scale: 1 }}
              transition={FLOW_SPRING}
              className={`${showMetaCard ? "agent-flow-node-btn px-1.5 pt-0.5 pb-1.5" : "p-0"} absolute top-0 left-0 flex cursor-pointer flex-col items-center gap-1.5 rounded-xl text-center transition-colors`}
              style={{
                width: `${MAIN_NODE_W}px`,
                background: showMetaCard && selected ? "var(--accent-tint)" : "transparent",
                outline: showMetaCard && selected ? "1px solid var(--border-active)" : "none",
              }}
            >
              <IrisDepthOrbit
                visible={!rootExpanded && orbitSatellites.length > 0}
                portraitSize={MAIN_PORTRAIT_SIZE}
                isDark={isDark}
                satellites={orbitSatellites}
              >
                <div
                  className="relative flex items-center justify-center rounded-full p-0"
                  style={{
                    width: `${MAIN_PORTRAIT_SIZE}px`,
                    height: `${MAIN_PORTRAIT_SIZE}px`,
                    background: "transparent",
                    boxShadow: isDark
                      ? "0 6px 16px rgba(0, 0, 0, 0.36)"
                      : "0 4px 12px rgba(15, 23, 42, 0.08)",
                  }}
                >
                  <IrisLivePortrait
                    src={baseSrc}
                    blinkSrc={blinkSrc}
                    happySrc={happySrc}
                    winkSrc={winkSrc}
                    laughSrc={laughSrc}
                    alt={mainAgent.name}
                    size={MAIN_PORTRAIT_SIZE - 2}
                    enabled={!rootExpanded}
                  />
                  <AvatarLightRing
                    size={MAIN_PORTRAIT_SIZE}
                    mode={tree.mainStatus}
                    color={ringColor}
                    peakColor={ringPeak}
                    durationSec={2.7}
                    animated={!rootExpanded}
                  />
                  <AnimatePresence>
                    {showMetaCard && (
                      <motion.span
                        key="root-badge"
                        initial={{ opacity: 0, scale: 0.72 }}
                        animate={{ opacity: 1, scale: 1 }}
                        exit={{ opacity: 0, scale: 0.72 }}
                        transition={{ duration: 0.16 }}
                        className="font-code absolute -right-0.5 bottom-0.5 z-[25] rounded px-1.5 py-0.5 text-[9px] font-bold tracking-tight"
                        style={{
                          background: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        ROOT
                      </motion.span>
                    )}
                  </AnimatePresence>
                </div>
              </IrisDepthOrbit>

              <AnimatePresence initial={false}>
                {showMetaCard && (
                  <motion.div
                    key="iris-meta-labels"
                    data-iris-meta-labels="true"
                    initial={{ opacity: 0, y: -4 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0, y: -4 }}
                    transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
                    className="flex w-full flex-col items-center gap-0.5"
                  >
                    <span
                      className="w-full truncate text-[13px] leading-tight font-semibold"
                      style={{ color: "var(--text-primary)" }}
                    >
                      {mainAgent.name}
                    </span>
                    <span
                      className="font-code w-full truncate text-[10.5px] leading-tight"
                      style={{ color: "var(--text-faint)" }}
                    >
                      {mainAgent.model}
                    </span>
                  </motion.div>
                )}
              </AnimatePresence>
            </motion.button>
          );
        })()}

        {/* Branch Nodes: Spring-Gliding Group Hubs & Blooming/Retracting Sub-Agents */}
        <AnimatePresence initial={false}>
          {tree.nodes.map((node) => {
            if (node.kind === "nest") {
              const { group, expanded: isOpen, flowStatus } = node;
              const ringColor = statusRingColor(flowStatus, group.accent, isDark);
              const ringPeak = statusRingPeak(flowStatus, group.accent);
              const focusLead = () => {
                const target =
                  group.members.find(
                    (m) => m.status === "error" || m.status === "asking" || m.status === "running",
                  ) ?? group.members[0];
                if (target) onFocusAgent(target.id);
              };
              return (
                <motion.button
                  key={node.id}
                  type="button"
                  aria-expanded={isOpen}
                  onClick={() => {
                    toggleGroup(group.id);
                    focusLead();
                  }}
                  initial={{ x: tree.main.x, y: tree.main.y, opacity: 0, scale: 0.72 }}
                  animate={{ x: node.x, y: node.y, opacity: 1, scale: 1 }}
                  exit={{ x: tree.main.x, y: tree.main.y, opacity: 0, scale: 0.72 }}
                  transition={{
                    x: FLOW_SPRING,
                    y: FLOW_SPRING,
                    scale: FLOW_SPRING,
                    opacity: { duration: 0.18, ease: [0.22, 1, 0.36, 1] },
                  }}
                  className="agent-flow-node-btn absolute top-0 left-0 flex cursor-pointer flex-col items-center gap-1 rounded-lg px-1 py-0.5 text-center transition-colors"
                  style={{
                    width: `${NODE_W}px`,
                    background: "transparent",
                  }}
                >
                  <div
                    className="relative flex items-center justify-center rounded-full p-0"
                    style={{
                      width: `${GROUP_PORTRAIT_SIZE}px`,
                      height: `${GROUP_PORTRAIT_SIZE}px`,
                      background: "transparent",
                    }}
                  >
                    <span
                      className="block overflow-hidden rounded-full"
                      style={{ width: GROUP_PORTRAIT_SIZE - 2, height: GROUP_PORTRAIT_SIZE - 2 }}
                    >
                      <img
                        src="./image/team_ensemble.png"
                        alt={group.label}
                        width={GROUP_PORTRAIT_SIZE - 2}
                        height={GROUP_PORTRAIT_SIZE - 2}
                        draggable={false}
                        className="h-full w-full object-cover object-center select-none"
                      />
                    </span>
                    <AvatarLightRing
                      size={GROUP_PORTRAIT_SIZE}
                      mode={flowStatus}
                      color={ringColor}
                      peakColor={ringPeak}
                      durationSec={2.4}
                      animated={false}
                    />
                    <span
                      className="font-code absolute -right-0.5 -bottom-0.5 z-[25] flex h-[18px] min-w-[18px] items-center justify-center rounded-full px-1 text-[9px] font-bold"
                      style={{
                        background: ringColor,
                        color: "#FFFFFF",
                      }}
                    >
                      {group.members.length}
                    </span>
                  </div>
                  <span
                    className="w-full truncate text-[11.5px] leading-tight font-semibold"
                    style={{ color: "var(--text-primary)" }}
                  >
                    {group.label}
                  </span>
                </motion.button>
              );
            }

            const { agent, caption, accent, flowStatus, parentPos, isGroupChild } = node;
            const selected = focusedAgentId === agent.id;
            const ringColor = statusRingColor(flowStatus, accent, isDark);
            const ringPeak = statusRingPeak(flowStatus, accent);
            const badge =
              flowStatus === "error"
                ? { text: "ERR", bg: "#D13B4B", fg: "#FFFFFF" }
                : flowStatus === "asking"
                  ? { text: "ASK", bg: "#F59E0B", fg: "#FFFFFF" }
                  : flowStatus === "working"
                    ? { text: "RUN", bg: "#1A73E8", fg: "#FFFFFF" }
                    : null;

            return (
              <motion.button
                key={node.id}
                type="button"
                onClick={() => onFocusAgent(agent.id)}
                initial={
                  isGroupChild && parentPos
                    ? { x: parentPos.x, y: parentPos.y, opacity: 0, scale: 0.68 }
                    : { x: tree.main.x, y: tree.main.y, opacity: 0, scale: 0.72 }
                }
                animate={{ x: node.x, y: node.y, opacity: 1, scale: 1 }}
                exit={
                  isGroupChild && parentPos
                    ? { x: parentPos.x, y: parentPos.y, opacity: 0, scale: 0.68 }
                    : { x: tree.main.x, y: tree.main.y, opacity: 0, scale: 0.72 }
                }
                transition={{
                  x: FLOW_SPRING,
                  y: FLOW_SPRING,
                  scale: FLOW_SPRING,
                  opacity: { duration: 0.18, ease: [0.22, 1, 0.36, 1] },
                }}
                className="agent-flow-node-btn absolute top-0 left-0 flex cursor-pointer flex-col items-center gap-1 rounded-lg px-1 py-0.5 text-center transition-colors"
                style={{
                  width: `${NODE_W}px`,
                  background: selected ? "var(--accent-tint)" : "transparent",
                  outline: selected ? `1px solid ${ringColor}` : "none",
                }}
              >
                <div
                  className="relative flex items-center justify-center rounded-full p-0"
                  style={{
                    width: `${PORTRAIT_SIZE}px`,
                    height: `${PORTRAIT_SIZE}px`,
                    background: "transparent",
                  }}
                >
                  <SubAgentAvatar
                    src={resolveAssetUrl(agent.pack.avatarUrl)}
                    alt={agent.name}
                    size={PORTRAIT_SIZE - 2}
                    active={selected || flowStatus !== "idle"}
                    borderColor="transparent"
                  />
                  <AvatarLightRing
                    size={PORTRAIT_SIZE}
                    mode={flowStatus}
                    color={ringColor}
                    peakColor={ringPeak}
                    durationSec={2.25}
                    animated={false}
                  />
                  {badge && (
                    <span
                      className="font-code absolute -right-1 -bottom-0.5 z-[25] rounded px-1 text-[8px] font-bold tracking-tight"
                      style={{ background: badge.bg, color: badge.fg }}
                    >
                      {badge.text}
                    </span>
                  )}
                </div>
                <span
                  className="w-full truncate text-[11.5px] leading-tight font-semibold"
                  style={{ color: "var(--text-primary)" }}
                >
                  {agent.name}
                </span>
                {caption && (
                  <span
                    className="font-code w-full truncate text-[9.5px] leading-tight"
                    style={{ color: flowStatus === "idle" ? "var(--text-faint)" : ringColor }}
                  >
                    {caption}
                  </span>
                )}
              </motion.button>
            );
          })}
        </AnimatePresence>
      </motion.div>
      </div>
    </div>
  );
}
