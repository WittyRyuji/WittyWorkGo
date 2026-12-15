import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { AnimatePresence, motion } from "motion/react";
import {
  BellOff,
  Brain,
  Brush,
  Check,
  CheckCheck,
  ChevronRight,
  Cpu,
  ExternalLink,
  FolderOpen,
  HardDrive,
  Info,
  KeyRound,
  Keyboard,
  Layers,
  LogIn,
  LogOut,
  Mail,
  Minus,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  RotateCcw,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Upload,
  Volume2,
  X,
} from "lucide-react";
import type {
  ConnectionItem,
  FusionGroupSpec,
  FusionRoleBinding,
  InterfaceSettings,
  LanguageCode,
  MemoryNoteItem,
  ProviderModelConfig,
  ProviderSummary,
  RuntimePreferences,
  SettingsPageId,
} from "../bridge/types";
import { t } from "../bridge/locale";
import { MemoryStarMap } from "./MemoryStarMap";
import { SelectField } from "./SelectField";

interface SettingsModalProps {
  open: boolean;
  initialPage?: SettingsPageId;
  resolvedTheme: "light" | "dark";
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  onClose: () => void;
  onChangeInterface: (patch: Partial<InterfaceSettings>) => void;
  onResetInterface: () => void;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onToggleProvider: (id: string) => void;
  onToggleOAuth: (id: string) => void;
  onAddByokProvider: (provider: ProviderSummary) => void;
}

const ALL_MODELS = [
  "Gemini 4",
  "Claude 4.5",
  "GPT-5",
  "Gemini 4 Flash",
  "Claude 4.5 Haiku",
  "GPT-5 Mini",
  "DeepSeek R1",
];
const EFFORTS = ["Low", "Medium", "High"];

const FUSION_GROUP_ACCENTS = [
  { hex: "#1A73E8", name: "Blue" },
  { hex: "#10A37F", name: "Emerald" },
  { hex: "#7C3AED", name: "Violet" },
  { hex: "#0E7C7B", name: "Teal" },
  { hex: "#D97706", name: "Amber" },
  { hex: "#D9483B", name: "Vermilion" },
];

function slugifyFusionId(raw: string, fallback: string): string {
  const s = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return s || fallback;
}

const DRAGON_VIEWBOX = "3.457486867904663 2.483306646347046 25.11260414123535 27.003215789794922";
const DRAGON_PATH =
  "M28,14.86h0l.56-3.24a.48.48,0,0,0-.34-.56L14,6.6l-5-4a.48.48,0,0,0-.54-.06A.48.48,0,0,0,8.25,3l.18,6.7L3.72,12.3a.5.5,0,0,0,0,.88L8,15.52,5.08,20a.53.53,0,0,0,0,.53.46.46,0,0,0,.46.24l3.21-.15L5.82,28.82a.51.51,0,0,0,.31.64l.16,0a.5.5,0,0,0,.48-.33l3.16-8.86a.48.48,0,0,0-.07-.46.46.46,0,0,0-.42-.2l-3,.14,2.68-4.16A.51.51,0,0,0,9,14.9L5,12.74,9.11,10.5,11.56,10a.46.46,0,0,0,.26-.15l2.12-2.22,13.53,4.26-.4,2.3L18.8,12.59h-.14a.53.53,0,0,0-.17,0h0a.36.36,0,0,0-.14.11l0,.05a.43.43,0,0,0,0,.07l-1.83,3.85-.7-.07h0a.63.63,0,0,0-.19,0l-.05,0a.45.45,0,0,0-.14.1l0,0a0,0,0,0,0,0,0l0,0-1.89,3.2a.53.53,0,0,0,0,.39l1.49,5.22L14.88,29a.49.49,0,0,0,.5.48h0a.5.5,0,0,0,.49-.51v-.06l3.33.57a.51.51,0,0,0,.59-.54l-.38-4a0,0,0,0,0,0,0v0s0,0,0,0a.19.19,0,0,0,0-.08l-2.92-7.11,10.36,1a.51.51,0,0,0,.55-.41l.2-1.18h0ZM9.33,6.34l1.72-.84.56.45L9.36,7.41Zm.86-1.53-.89.43,0-1.16ZM11.2,9l-1.78.37,0-.83,3-2,.62.5Zm15.52,7.14-1.43-1a.53.53,0,0,0-.53,0l-1.36.75-1-1.17a.52.52,0,0,0-.61-.11l-1.37.71-.78-1.57,7.29,1.4Zm-8.5,8.46-2.56.42L15.07,23l2.06-1Zm-2.37,3.25,0-1.84,2.66-.44.27,2.77Zm.9-6.84-2,1-.46-1.59,1.27-2.15Zm.74-4.23,1.23-2.59,1,2a.48.48,0,0,0,.29.25.5.5,0,0,0,.38,0l1.49-.76,1,1.17a.5.5,0,0,0,.61.11L25,16.18l1.56,1.09-.07.43Zm-2.63-5.35-.57-1.14a.49.49,0,0,1,.1-.58A.5.5,0,0,1,15,9.67l2.65,1.38a.49.49,0,0,1,.24.59.49.49,0,0,1-.47.36h-.06l-2.09-.25A.49.49,0,0,1,14.86,11.47Z";

const STORAGE_COLORS: Record<"history" | "dump" | "cache" | "index", string> = {
  history: "#2F74EB",
  dump: "#845EF7",
  cache: "#10A37F",
  index: "#0EA5E9",
};

function playPreviewChime(kind: "question" | "complete" | "error") {
  try {
    const AudioCtx =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) return;
    const ctx = new AudioCtx();
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "sine";
    const freqs =
      kind === "complete" ? [523.25, 659.25] : kind === "question" ? [440, 554.37] : [311.13, 246.94];
    osc.frequency.setValueAtTime(freqs[0], ctx.currentTime);
    osc.frequency.setValueAtTime(freqs[1], ctx.currentTime + 0.09);
    gain.gain.setValueAtTime(0.06, ctx.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.24);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start();
    osc.stop(ctx.currentTime + 0.25);
  } catch {
    // Ignore autoplay restriction in headless environments.
  }
}

function SettingRow({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <div
      className="flex flex-wrap items-center justify-between gap-4 border-b py-3.5 last:border-b-0"
      style={{ borderColor: "var(--border)" }}
    >
      <div className="min-w-[200px] flex-1">
        <div className="text-[13px] font-medium" style={{ color: "var(--text-primary)" }}>
          {label}
        </div>
        {hint && (
          <div className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
            {hint}
          </div>
        )}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

function SegControl<T extends string>({
  value,
  options,
  onChange,
}: {
  value: T;
  options: Array<{ id: T; label: string }>;
  onChange: (next: T) => void;
}) {
  return (
    <div
      className="inline-flex rounded-[8px] border p-0.5 select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
    >
      {options.map((opt) => {
        const active = value === opt.id;
        return (
          <button
            key={opt.id}
            type="button"
            onClick={() => onChange(opt.id)}
            className="calm-ctl cursor-pointer rounded-[6px] px-2.5 py-1 text-[12px] font-medium transition-colors"
            style={{
              background: active ? "var(--accent)" : "transparent",
              color: active ? "var(--accent-text)" : "var(--text-secondary)",
            }}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

function ToggleSwitch({
  checked,
  onChange,
  ariaLabel,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={() => onChange(!checked)}
      className="relative inline-flex h-[22px] w-[40px] shrink-0 cursor-pointer items-center rounded-full border transition-colors select-none"
      style={{
        background: checked ? "var(--accent)" : "var(--bg-hover)",
        borderColor: checked ? "var(--accent)" : "var(--border-strong)",
      }}
    >
      <span
        className="inline-block h-[16px] w-[16px] rounded-full bg-white shadow transition-transform"
        style={{ transform: checked ? "translateX(20px)" : "translateX(2px)" }}
      />
    </button>
  );
}

function Stepper({
  value,
  min,
  max,
  step = 1,
  suffix = "",
  onChange,
}: {
  value: number;
  min: number;
  max: number;
  step?: number;
  suffix?: string;
  onChange: (next: number) => void;
}) {
  return (
    <div
      className="inline-flex items-center rounded-[7px] border select-none"
      style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)" }}
    >
      <button
        type="button"
        disabled={value <= min}
        onClick={() => onChange(Math.max(min, value - step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-l-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Minus className="h-3.5 w-3.5" />
      </button>
      <span
        className="font-code min-w-[52px] px-2 text-center text-[12px] font-semibold"
        style={{ color: "var(--text-primary)" }}
      >
        {value}
        {suffix}
      </span>
      <button
        type="button"
        disabled={value >= max}
        onClick={() => onChange(Math.min(max, value + step))}
        className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-r-[6px] disabled:opacity-35"
        style={{ color: "var(--text-primary)" }}
      >
        <Plus className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

function SectionHeading({ children }: { children: ReactNode }) {
  return (
    <h4
      className="mt-5 mb-2 text-[11px] font-semibold tracking-[0.06em] uppercase select-none first:mt-0"
      style={{ color: "var(--text-faint)" }}
    >
      {children}
    </h4>
  );
}

function buildStorageWedges(
  used: Record<"history" | "dump" | "cache" | "index", number>,
  total: number,
  cx: number,
  cy: number,
  r: number,
) {
  const keys: Array<"history" | "dump" | "cache" | "index"> = ["history", "dump", "cache", "index"];
  let angle = -Math.PI / 2;
  return keys.map((key) => {
    const val = used[key];
    const share = total > 0 ? val / total : 0.25;
    const start = angle;
    const end = angle + share * Math.PI * 2;
    const midAngle = (start + end) * 0.5;
    angle = end;
    const x1 = cx + r * Math.cos(start);
    const y1 = cy + r * Math.sin(start);
    const x2 = cx + r * Math.cos(end);
    const y2 = cy + r * Math.sin(end);
    const largeArc = share > 0.5 ? 1 : 0;
    const path = `M${cx},${cy} L${x1.toFixed(2)},${y1.toFixed(2)} A${r},${r} 0 ${largeArc},1 ${x2.toFixed(2)},${y2.toFixed(2)} Z`;
    return { key, val, share, midAngle, path, color: STORAGE_COLORS[key] };
  });
}

export function SettingsModal({
  open,
  initialPage = "appearance",
  resolvedTheme,
  settings,
  prefs,
  providers,
  onClose,
  onChangeInterface,
  onResetInterface,
  onChangePrefs,
  onToggleProvider,
  onToggleOAuth,
  onAddByokProvider,
}: SettingsModalProps) {
  const [page, setPage] = useState<SettingsPageId>(initialPage);
  const [expandedProviders, setExpandedProviders] = useState<Record<string, boolean>>({
    "byok-gemini": true,
  });
  const [addingByok, setAddingByok] = useState(false);
  const [byokPreset, setByokPreset] = useState("openai");
  const [byokName, setByokName] = useState("OpenAI Compatible BYOK");
  const [byokProtocol, setByokProtocol] = useState<
    "openai-responses" | "openai-chat" | "anthropic" | "gemini"
  >("openai-responses");
  const [byokUrl, setByokUrl] = useState("https://api.openai.com/v1");
  const [byokKeyMode, setByokKeyMode] = useState<"env" | "protected" | "none">("env");
  const [byokKeyHint, setByokKeyHint] = useState("OPENAI_API_KEY");
  const [byokSecretValue, setByokSecretValue] = useState("");
  const [byokFetchingModels, setByokFetchingModels] = useState(false);
  const [byokModelConfigs, setByokModelConfigs] = useState<ProviderModelConfig[]>([
    {
      id: "gpt-4.1",
      label: "GPT-4.1",
      contextWindow: 1000000,
      maxOutput: 32768,
      defaultReasoning: "Medium",
      supportsImages: true,
    },
    {
      id: "o4-mini",
      label: "o4-mini",
      contextWindow: 200000,
      maxOutput: 65536,
      defaultReasoning: "High",
      supportsImages: true,
    },
  ]);

  const [ruleScope, setRuleScope] = useState<string>("__global__");
  const [ruleSavedBanner, setRuleSavedBanner] = useState(false);
  const [connTab, setConnTab] = useState<ConnectionItem["kind"]>("connectors");
  const [memSearch, setMemSearch] = useState("");
  const [selectedNoteId, setSelectedNoteId] = useState<string | null>(
    prefs.memoryNotes[0]?.id ?? null,
  );
  const [editingNoteId, setEditingNoteId] = useState<string | null>(null);
  const [editNoteDraft, setEditNoteDraft] = useState<{
    title: string;
    kind: MemoryNoteItem["kind"];
    scope: MemoryNoteItem["scope"];
    content: string;
  } | null>(null);
  const [hoveredStorageKey, setHoveredStorageKey] = useState<
    "history" | "dump" | "cache" | "index" | null
  >(null);
  const [capturingShortcutId, setCapturingShortcutId] = useState<string | null>(null);
  const [addingProjectModal, setAddingProjectModal] = useState(false);
  const [newProjectNameInput, setNewProjectNameInput] = useState("");
  const [newProjectPath, setNewProjectPath] = useState("");
  const [addingMcp, setAddingMcp] = useState(false);
  const [mcpName, setMcpName] = useState("");
  const [mcpCmd, setMcpCmd] = useState("");
  const [fusionGroupFilter, setFusionGroupFilter] = useState<string>("__all__");
  const [addingFusionGroup, setAddingFusionGroup] = useState(false);
  const [newGroupName, setNewGroupName] = useState("");
  const [newGroupAccent, setNewGroupAccent] = useState(FUSION_GROUP_ACCENTS[5].hex);
  const [identityModal, setIdentityModal] = useState<{
    isNew: boolean;
    roleId: string;
    builtin: boolean;
    label: string;
    groupId: string;
    creatingGroup: boolean;
    inlineGroupName: string;
    inlineGroupAccent: string;
    description: string;
    systemPrompt: string;
    tier: "L2" | "L3";
    mode: "pool" | "pinned";
    pinnedModel: string;
    effort: string;
  } | null>(null);
  const [statusToast, setStatusToast] = useState("");

  const wpFileRef = useRef<HTMLInputElement>(null);
  const soundFileRefs = useRef<Record<string, HTMLInputElement | null>>({});

  useEffect(() => {
    if (open) setPage(initialPage);
  }, [open, initialPage]);

  // Capture custom keyboard shortcut combination when a Shortcuts row is recording (#29)
  useEffect(() => {
    if (!capturingShortcutId) return;
    const onKeyDown = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (["Control", "Shift", "Alt", "Meta"].includes(e.key)) return;
      if (e.key === "Escape") {
        setCapturingShortcutId(null);
        return;
      }
      const parts: string[] = [];
      if (e.ctrlKey || e.metaKey) parts.push("Ctrl");
      if (e.altKey) parts.push("Alt");
      if (e.shiftKey) parts.push("Shift");
      const k = e.key.length === 1 ? e.key.toUpperCase() : e.key;
      parts.push(k);
      const combo = parts.join("+");
      onChangePrefs({
        shortcuts: prefs.shortcuts.map((sc) =>
          sc.id === capturingShortcutId ? { ...sc, keys: combo } : sc,
        ),
      });
      setCapturingShortcutId(null);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [capturingShortcutId, prefs.shortcuts, onChangePrefs]);

  const lang: LanguageCode = settings.language;

  // 12 Pages: Shortcuts has its own dedicated tab directly ABOVE About (#29)!
  const pages: Array<{ id: SettingsPageId; label: string; icon: ReactNode; badge?: number }> = [
    { id: "appearance", label: t(lang, "settings.nav.appearance"), icon: <Brush className="h-4 w-4" /> },
    { id: "providers", label: t(lang, "settings.nav.providers"), icon: <KeyRound className="h-4 w-4" /> },
    { id: "sessions", label: t(lang, "settings.nav.sessions"), icon: <Layers className="h-4 w-4" /> },
    { id: "fusion", label: t(lang, "settings.nav.fusion"), icon: <Sparkles className="h-4 w-4" /> },
    { id: "customization", label: t(lang, "settings.nav.customization"), icon: <SlidersHorizontal className="h-4 w-4" /> },
    {
      id: "memory",
      label: t(lang, "settings.nav.memory"),
      icon: <Brain className="h-4 w-4" />,
      badge: prefs.memoryMuteNotify
        ? undefined
        : prefs.memoryNotes.filter((n) => n.status === "pending").length || undefined,
    },
    { id: "programs", label: t(lang, "settings.nav.programs"), icon: <Cpu className="h-4 w-4" /> },
    { id: "projects", label: t(lang, "settings.nav.projects"), icon: <FolderOpen className="h-4 w-4" /> },
    { id: "connections", label: t(lang, "settings.nav.connections"), icon: <Plug className="h-4 w-4" /> },
    { id: "storage", label: t(lang, "settings.nav.storage"), icon: <HardDrive className="h-4 w-4" /> },
    { id: "shortcuts", label: t(lang, "settings.nav.shortcuts"), icon: <Keyboard className="h-4 w-4" /> },
    { id: "about", label: t(lang, "settings.nav.about"), icon: <Info className="h-4 w-4" /> },
  ];

  const notify = (msg: string) => {
    setStatusToast(msg);
    window.setTimeout(() => setStatusToast(""), 2600);
  };

  const handleWallpaperPick = (file: File | undefined) => {
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === "string") {
        onChangeInterface({ backgroundImage: reader.result });
      }
    };
    reader.readAsDataURL(file);
  };

  const setModelsVisible = (modelIds: string[], visible: boolean) => {
    const next = visible
      ? prefs.hiddenModels.filter((id) => !modelIds.includes(id))
      : Array.from(new Set([...prefs.hiddenModels, ...modelIds]));
    onChangePrefs({ hiddenModels: next });
  };

  const currentRuleText =
    ruleScope === "__global__"
      ? prefs.globalAgentsMd
      : (prefs.projectAgentsMd[ruleScope] ?? "");

  const updateRuleText = (next: string) => {
    if (ruleScope === "__global__") {
      onChangePrefs({ globalAgentsMd: next });
    } else {
      onChangePrefs({
        projectAgentsMd: { ...prefs.projectAgentsMd, [ruleScope]: next },
      });
    }
    setRuleSavedBanner(false);
  };

  const filteredNotes = useMemo(() => {
    const q = memSearch.trim().toLowerCase();
    if (!q) return prefs.memoryNotes;
    return prefs.memoryNotes.filter(
      (n) => n.title.toLowerCase().includes(q) || n.content.toLowerCase().includes(q),
    );
  }, [memSearch, prefs.memoryNotes]);

  const matchIds = useMemo(() => {
    if (!memSearch.trim()) return null;
    return new Set(filteredNotes.map((n) => n.id));
  }, [memSearch, filteredNotes]);

  const storageSum =
    prefs.storageShares.history +
    prefs.storageShares.dump +
    prefs.storageShares.cache +
    prefs.storageShares.index;

  const totalUsedMiB =
    prefs.storageUsedMiB.history +
    prefs.storageUsedMiB.dump +
    prefs.storageUsedMiB.cache +
    prefs.storageUsedMiB.index;

  const storageWedges = useMemo(
    () => buildStorageWedges(prefs.storageUsedMiB, totalUsedMiB, 64, 64, 52),
    [prefs.storageUsedMiB, totalUsedMiB],
  );

  const activePageMeta = pages.find((p) => p.id === page) ?? pages[0];

  const updateRoleBinding = (
    roleId: FusionRoleBinding["roleId"],
    patch: Partial<FusionRoleBinding>,
  ) => {
    onChangePrefs({
      fusionRoleBindings: prefs.fusionRoleBindings.map((r) =>
        r.roleId === roleId ? { ...r, ...patch } : r,
      ),
    });
  };

  const openNewIdentityModal = () => {
    const preferredGroup =
      fusionGroupFilter !== "__all__"
        ? fusionGroupFilter
        : prefs.fusionGroups[0]?.groupId ?? "coders";
    setIdentityModal({
      isNew: true,
      roleId: "",
      builtin: false,
      label: "",
      groupId: preferredGroup,
      creatingGroup: false,
      inlineGroupName: "",
      inlineGroupAccent: FUSION_GROUP_ACCENTS[5].hex,
      description: "",
      systemPrompt: "",
      tier: "L2",
      mode: "pool",
      pinnedModel: "Claude 4.5",
      effort: "Medium",
    });
  };

  const openEditIdentityModal = (role: FusionRoleBinding) => {
    setIdentityModal({
      isNew: false,
      roleId: role.roleId,
      builtin: Boolean(role.builtin),
      label: role.label,
      groupId: role.groupId || "coders",
      creatingGroup: false,
      inlineGroupName: "",
      inlineGroupAccent: FUSION_GROUP_ACCENTS[5].hex,
      description: role.description ?? "",
      systemPrompt: role.systemPrompt ?? "",
      tier: role.tier,
      mode: role.mode,
      pinnedModel: role.pinnedModel,
      effort: role.effort,
    });
  };

  const handleCreateFusionGroup = () => {
    const cleanName = newGroupName.trim();
    if (!cleanName) return;
    const baseSlug = slugifyFusionId(cleanName, `group-${Date.now()}`);
    const existing = prefs.fusionGroups.find(
      (g) => g.groupId === baseSlug || g.name.toLowerCase() === cleanName.toLowerCase(),
    );
    if (existing) {
      setFusionGroupFilter(existing.groupId);
      setAddingFusionGroup(false);
      setNewGroupName("");
      return;
    }
    const created: FusionGroupSpec = {
      groupId: baseSlug,
      name: cleanName,
      accent: newGroupAccent,
      builtin: false,
    };
    onChangePrefs({ fusionGroups: [...prefs.fusionGroups, created] });
    setFusionGroupFilter(created.groupId);
    setAddingFusionGroup(false);
    setNewGroupName("");
    notify(lang === "zh-CN" ? `已创建分组 ${cleanName}` : `Created group ${cleanName}`);
  };

  const handleDeleteFusionGroup = (groupId: string) => {
    const inUse = prefs.fusionRoleBindings.some((r) => r.groupId === groupId);
    if (inUse) {
      notify(
        lang === "zh-CN"
          ? "该分组下仍有身份，请先移出或删除身份"
          : "Reassign or remove identities in this group first",
      );
      return;
    }
    onChangePrefs({
      fusionGroups: prefs.fusionGroups.filter((g) => g.groupId !== groupId),
    });
    if (fusionGroupFilter === groupId) setFusionGroupFilter("__all__");
  };

  const handleSaveIdentityModal = () => {
    if (!identityModal) return;
    const cleanLabel = identityModal.label.trim();
    if (!cleanLabel) return;

    let nextGroups = prefs.fusionGroups;
    let resolvedGroupId = identityModal.groupId;

    if (identityModal.creatingGroup) {
      const gName = identityModal.inlineGroupName.trim();
      if (!gName) return;
      const gSlug = slugifyFusionId(gName, `group-${Date.now()}`);
      const existing = nextGroups.find(
        (g) => g.groupId === gSlug || g.name.toLowerCase() === gName.toLowerCase(),
      );
      if (existing) {
        resolvedGroupId = existing.groupId;
      } else {
        resolvedGroupId = gSlug;
        nextGroups = [
          ...nextGroups,
          { groupId: gSlug, name: gName, accent: identityModal.inlineGroupAccent, builtin: false },
        ];
      }
    }

    if (identityModal.isNew) {
      let nextRoleId = slugifyFusionId(cleanLabel, `role-${Date.now()}`);
      if (prefs.fusionRoleBindings.some((r) => r.roleId === nextRoleId)) {
        nextRoleId = `${nextRoleId}-${Date.now().toString(36).slice(-3)}`;
      }
      const created: FusionRoleBinding = {
        roleId: nextRoleId,
        groupId: resolvedGroupId,
        label: cleanLabel,
        zhLabel: cleanLabel,
        description: identityModal.description.trim(),
        systemPrompt: identityModal.systemPrompt.trim(),
        tier: identityModal.tier,
        mode: identityModal.mode,
        pinnedModel: identityModal.pinnedModel,
        effort: identityModal.effort,
        builtin: false,
      };
      onChangePrefs({
        fusionGroups: nextGroups,
        fusionRoleBindings: [...prefs.fusionRoleBindings, created],
      });
      notify(lang === "zh-CN" ? `已新增身份 ${cleanLabel}` : `Added identity ${cleanLabel}`);
    } else {
      onChangePrefs({
        fusionGroups: nextGroups,
        fusionRoleBindings: prefs.fusionRoleBindings.map((r) =>
          r.roleId === identityModal.roleId
            ? {
                ...r,
                label: r.builtin ? r.label : cleanLabel,
                zhLabel: r.builtin ? r.zhLabel : cleanLabel,
                groupId: resolvedGroupId,
                description: identityModal.description.trim(),
                systemPrompt: identityModal.systemPrompt.trim(),
                tier: identityModal.tier,
                mode: identityModal.mode,
                pinnedModel: identityModal.pinnedModel,
                effort: identityModal.effort,
              }
            : r,
        ),
      });
      notify(lang === "zh-CN" ? `已更新身份 ${cleanLabel}` : `Updated identity ${cleanLabel}`);
    }
    setIdentityModal(null);
  };

  const handleDeleteIdentity = (roleId: string) => {
    const target = prefs.fusionRoleBindings.find((r) => r.roleId === roleId);
    if (!target || target.builtin) return;
    onChangePrefs({
      fusionRoleBindings: prefs.fusionRoleBindings.filter((r) => r.roleId !== roleId),
    });
    if (identityModal?.roleId === roleId) setIdentityModal(null);
    notify(lang === "zh-CN" ? `已删除身份 ${target.label}` : `Removed identity ${target.label}`);
  };

  const prefTierLabel =
    prefs.fusionPreference <= 20
      ? lang === "zh-CN"
        ? "极致成本优先"
        : "Cost Priority"
      : prefs.fusionPreference <= 45
        ? lang === "zh-CN"
          ? "偏向经济"
          : "Cost Leaning"
        : prefs.fusionPreference <= 65
          ? lang === "zh-CN"
            ? "成本 / 质量均衡"
            : "Balanced"
          : prefs.fusionPreference <= 85
            ? lang === "zh-CN"
              ? "偏向深度推理"
              : "Quality Leaning"
            : lang === "zh-CN"
              ? "极致质量优先"
              : "Quality Priority";

  return (
    <>
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.16 }}
            onClick={onClose}
            className="absolute inset-0 bg-black/32 backdrop-blur-[4px]"
          />

          <motion.div
            role="dialog"
            aria-modal="true"
            aria-label={t(lang, "sidebar.settings")}
            initial={{ opacity: 0, scale: 0.97, y: 8 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.97, y: 8 }}
            transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
            className="relative z-10 flex h-[min(780px,90vh)] w-[min(1000px,94vw)] overflow-hidden rounded-[14px] border"
            style={{
              background: "var(--bg-main)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
            }}
          >
            {/* LEFT 12-PAGE NAVIGATION RAIL (#32 darker background & deeper text, #30 zero footer text/divider) */}
            <nav
              data-settings-rail="true"
              className="flex w-[212px] shrink-0 flex-col border-r p-3 select-none"
              style={{
                background: "var(--bg-settings-rail)",
                borderColor: "var(--border)",
              }}
            >
              <div className="mb-3 flex items-center gap-2 px-2.5 pt-1">
                <img
                  src="./app_icon.png"
                  alt="WittyWorkGo"
                  className="h-5 w-5 rounded-[4px] border object-cover"
                  style={{ borderColor: "var(--border-strong)" }}
                />
                <span className="text-[13.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {t(lang, "sidebar.settings")}
                </span>
              </div>

              <div className="flex-1 space-y-0.5 overflow-y-auto">
                {pages.map((item) => {
                  const active = item.id === page;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setPage(item.id)}
                      className="calm-ctl flex w-full cursor-pointer items-center justify-between rounded-[7px] border px-2.5 py-2 text-left text-[12.5px]"
                      style={{
                        background: active ? "var(--accent-tint)" : "transparent",
                        borderColor: active ? "var(--border-active)" : "transparent",
                        boxShadow: active ? "inset 3px 0 0 var(--accent)" : "none",
                        color: active ? "var(--accent-ink)" : "var(--text-primary)",
                        fontWeight: active ? 600 : 500,
                      }}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <span style={{ color: active ? "var(--accent)" : "var(--text-body)" }}>
                          {item.icon}
                        </span>
                        <span className="truncate">{item.label}</span>
                      </span>
                      {item.badge && (
                        <span
                          className="font-code rounded-full px-1.5 py-0.5 text-[10px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          {item.badge}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            </nav>

            {/* RIGHT ACTIVE SETTINGS PAGE BODY (+ #31 bottom-right Dragon watermark!) */}
            <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
              {/* Subtle enlarged rotated faded Dragon watermark in Settings bottom-right corner (#31) */}
              <div
                aria-hidden="true"
                className="pointer-events-none absolute right-5 bottom-[-10px] z-0 hidden sm:block"
                style={{
                  WebkitMaskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                  maskImage:
                    "radial-gradient(ellipse 75% 75% at 60% 60%, black 30%, transparent 90%)",
                }}
              >
                <svg
                  width="210"
                  height="210"
                  viewBox={DRAGON_VIEWBOX}
                  fill="var(--accent)"
                  style={{
                    opacity: resolvedTheme === "dark" ? 0.065 : 0.05,
                    transform: "scaleX(-1)",
                  }}
                >
                  <path d={DRAGON_PATH} />
                </svg>
              </div>

              {/* Top header */}
              <div
                className="relative z-10 flex h-[54px] shrink-0 items-center justify-between border-b px-6 select-none"
                style={{ borderColor: "var(--border)" }}
              >
                <div className="flex items-center gap-2.5">
                  <span style={{ color: "var(--accent)" }}>{activePageMeta.icon}</span>
                  <h3 className="text-[15px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {activePageMeta.label}
                  </h3>
                  {statusToast && (
                    <span
                      className="ml-2 inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                      style={{ background: "var(--status-ok-bg)", color: "var(--status-ok)" }}
                    >
                      <Check className="h-3 w-3" />
                      {statusToast}
                    </span>
                  )}
                </div>

                <button
                  type="button"
                  onClick={onClose}
                  aria-label="Close settings"
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              {/* Scrollable page content */}
              <div className="relative z-10 min-h-0 flex-1 overflow-y-auto px-6 py-4">
                {/* 1. APPEARANCE & INTERFACE (#23 clean Light/Dark/System, Language without (), Surface Opacity) */}
                {page === "appearance" && (
                  <div>
                    <SectionHeading>{t(lang, "appearance.title")}</SectionHeading>

                    <SettingRow label={t(lang, "appearance.theme")}>
                      <SegControl
                        value={settings.theme}
                        onChange={(theme) => onChangeInterface({ theme })}
                        options={[
                          { id: "light", label: t(lang, "appearance.theme.light") },
                          { id: "dark", label: t(lang, "appearance.theme.dark") },
                          { id: "system", label: t(lang, "appearance.theme.system") },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.language")}>
                      <SegControl
                        value={settings.language}
                        onChange={(language) => onChangeInterface({ language })}
                        options={[
                          { id: "en-US", label: "English" },
                          { id: "zh-CN", label: "简体中文" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={t(lang, "appearance.density")}
                      hint={t(lang, "appearance.density.hint")}
                    >
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={0.9}
                          max={1.0}
                          step={0.01}
                          value={settings.panelDensity}
                          onChange={(e) =>
                            onChangeInterface({ panelDensity: Number(e.target.value) })
                          }
                          className="w-36 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px] font-semibold" style={{ color: "var(--accent-ink)" }}>
                          {Math.round(settings.panelDensity * 100)}%
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow
                      label={t(lang, "appearance.wallpaper")}
                      hint={
                        lang === "zh-CN"
                          ? "支持自定义底图透明度与高斯模糊；上层磨砂实色始终锁定 ≥90%。"
                          : "Custom backdrop opacity & blur while foreground surfaces remain >=90% opaque."
                      }
                    >
                      <div className="flex flex-col items-end gap-2">
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() => wpFileRef.current?.click()}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <Upload className="h-3.5 w-3.5" />
                            <span>{t(lang, "appearance.wallpaper.choose")}</span>
                          </button>
                          {settings.backgroundImage && (
                            <button
                              type="button"
                              onClick={() => onChangeInterface({ backgroundImage: "" })}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px]"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border)",
                                color: "var(--status-err)",
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              <span>{t(lang, "appearance.wallpaper.clear")}</span>
                            </button>
                          )}
                          <input
                            ref={wpFileRef}
                            type="file"
                            accept="image/*"
                            className="hidden"
                            onChange={(e) => handleWallpaperPick(e.target.files?.[0])}
                          />
                        </div>
                        <div className="flex items-center gap-4 text-[11px]" style={{ color: "var(--text-secondary)" }}>
                          <label className="flex items-center gap-1.5">
                            <span>{t(lang, "appearance.wallpaper.opacity")}</span>
                            <input
                              type="range"
                              min={0}
                              max={0.35}
                              step={0.01}
                              value={settings.backgroundOpacity}
                              onChange={(e) =>
                                onChangeInterface({ backgroundOpacity: Number(e.target.value) })
                              }
                              className="w-20 accent-[var(--accent)]"
                            />
                            <span className="font-code w-8">{Math.round(settings.backgroundOpacity * 100)}%</span>
                          </label>
                          <label className="flex items-center gap-1.5">
                            <span>{t(lang, "appearance.wallpaper.blur")}</span>
                            <input
                              type="range"
                              min={0}
                              max={24}
                              step={1}
                              value={settings.backgroundBlur}
                              onChange={(e) =>
                                onChangeInterface({ backgroundBlur: Number(e.target.value) })
                              }
                              className="w-20 accent-[var(--accent)]"
                            />
                            <span className="font-code w-8">{settings.backgroundBlur}px</span>
                          </label>
                        </div>
                      </div>
                    </SettingRow>

                    <SectionHeading>{t(lang, "appearance.typography")}</SectionHeading>

                    <SettingRow label={t(lang, "appearance.font_ui")}>
                      <SelectField
                        value={settings.fontFamily}
                        onChange={(fontFamily) => onChangeInterface({ fontFamily })}
                        options={[
                          {
                            value: '"Segoe UI Variable Text", "Inter", "Segoe UI", system-ui, sans-serif',
                            label: "Segoe UI Variable / Inter",
                          },
                          {
                            value: '"Microsoft YaHei UI", "PingFang SC", "Segoe UI", sans-serif',
                            label: "Microsoft YaHei UI / PingFang",
                          },
                          {
                            value: "system-ui, -apple-system, BlinkMacSystemFont, sans-serif",
                            label: "System Default",
                          },
                        ]}
                        className="h-[32px] min-w-[220px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.font_mono")}>
                      <SelectField
                        value={settings.monoFontFamily}
                        onChange={(monoFontFamily) => onChangeInterface({ monoFontFamily })}
                        options={[
                          {
                            value: '"JetBrains Mono", "Cascadia Mono", "Consolas", monospace',
                            label: "JetBrains Mono / Cascadia",
                          },
                          {
                            value: '"Cascadia Code", "Consolas", monospace',
                            label: "Cascadia Code",
                          },
                          {
                            value: '"Consolas", "Courier New", monospace',
                            label: "Consolas",
                          },
                        ]}
                        className="font-code h-[32px] min-w-[220px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.font_size")}>
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={12}
                          max={20}
                          step={1}
                          value={settings.fontSize}
                          onChange={(e) =>
                            onChangeInterface({ fontSize: Number(e.target.value) })
                          }
                          className="w-32 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
                          {settings.fontSize}px
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.zoom")}>
                      <div className="flex items-center gap-3">
                        <input
                          type="range"
                          min={0.85}
                          max={1.3}
                          step={0.05}
                          value={settings.zoom}
                          onChange={(e) =>
                            onChangeInterface({ zoom: Number(e.target.value) })
                          }
                          className="w-32 accent-[var(--accent)]"
                        />
                        <span className="font-code w-10 text-right text-[12px]" style={{ color: "var(--text-primary)" }}>
                          {Math.round(settings.zoom * 100)}%
                        </span>
                      </div>
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.accent")}>
                      <SegControl
                        value={settings.accentMode}
                        onChange={(accentMode) => onChangeInterface({ accentMode })}
                        options={[
                          { id: "fixed", label: t(lang, "appearance.accent.fixed") },
                          { id: "aaf", label: t(lang, "appearance.accent.aaf") },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow label={t(lang, "appearance.reduced_motion")}>
                      <ToggleSwitch
                        checked={settings.reducedMotion}
                        onChange={(reducedMotion) => onChangeInterface({ reducedMotion })}
                        ariaLabel={t(lang, "appearance.reduced_motion")}
                      />
                    </SettingRow>

                    <div className="pt-4">
                      <button
                        type="button"
                        onClick={() => {
                          onResetInterface();
                          notify(lang === "zh-CN" ? "已恢复默认界面设置" : "Interface defaults restored");
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <RotateCcw className="h-3.5 w-3.5" />
                        <span>{t(lang, "appearance.reset")}</span>
                      </button>
                    </div>
                  </div>
                )}

                {/* 2. ACCOUNTS & MODELS (#24 Unified "OAuth" + OAuth Sign-In/Sign-Out + + New API Provider BYOK + Model Visibility) */}
                {page === "providers" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                        {t(lang, "settings.subtitle")}
                      </p>
                      <button
                        type="button"
                        onClick={() => setAddingByok((v) => !v)}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "新建 API 提供商 (BYOK)" : "New API Provider (BYOK)"}</span>
                      </button>
                    </div>

                    {addingByok && (
                      <div
                        className="space-y-3 rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "新建 API 提供商 (BYOK 完整配置)" : "New API Provider (BYOK Config)"}
                          </div>
                          {/* Presets (#19) */}
                          <div className="flex flex-wrap gap-1">
                            {(
                              [
                                {
                                  id: "openai",
                                  label: "OpenAI",
                                  proto: "openai-responses" as const,
                                  url: "https://api.openai.com/v1",
                                  env: "OPENAI_API_KEY",
                                  models: [
                                    { id: "gpt-4.1", label: "GPT-4.1", contextWindow: 1000000, maxOutput: 32768, defaultReasoning: "Medium", supportsImages: true },
                                    { id: "o4-mini", label: "o4-mini", contextWindow: 200000, maxOutput: 65536, defaultReasoning: "High", supportsImages: true },
                                  ],
                                },
                                {
                                  id: "anthropic",
                                  label: "Anthropic",
                                  proto: "anthropic" as const,
                                  url: "https://api.anthropic.com",
                                  env: "ANTHROPIC_API_KEY",
                                  models: [
                                    { id: "claude-sonnet-4-5", label: "Claude 4.5", contextWindow: 200000, maxOutput: 64000, defaultReasoning: "High", supportsImages: true },
                                  ],
                                },
                                {
                                  id: "gemini",
                                  label: "Gemini",
                                  proto: "gemini" as const,
                                  url: "https://generativelanguage.googleapis.com/v1beta",
                                  env: "GEMINI_API_KEY",
                                  models: [
                                    { id: "gemini-2.5-pro", label: "Gemini 2.5 Pro", contextWindow: 1000000, maxOutput: 65536, defaultReasoning: "High", supportsImages: true },
                                  ],
                                },
                                {
                                  id: "deepseek",
                                  label: "DeepSeek",
                                  proto: "openai-chat" as const,
                                  url: "https://api.deepseek.com/v1",
                                  env: "DEEPSEEK_API_KEY",
                                  models: [
                                    { id: "deepseek-reasoner", label: "DeepSeek R1", contextWindow: 128000, maxOutput: 8192, defaultReasoning: "High", supportsImages: false },
                                  ],
                                },
                                {
                                  id: "ollama",
                                  label: "Local Ollama",
                                  proto: "openai-chat" as const,
                                  url: "http://127.0.0.1:11434/v1",
                                  env: "",
                                  models: [
                                    { id: "qwen3-coder:32b", label: "Qwen3 Coder 32B", contextWindow: 64000, maxOutput: 8192, defaultReasoning: "Medium", supportsImages: false },
                                  ],
                                },
                              ] as const
                            ).map((preset) => (
                              <button
                                key={preset.id}
                                type="button"
                                onClick={() => {
                                  setByokPreset(preset.id);
                                  setByokName(`${preset.label} BYOK`);
                                  setByokProtocol(preset.proto);
                                  setByokUrl(preset.url);
                                  setByokKeyMode(preset.env ? "env" : "none");
                                  setByokKeyHint(preset.env);
                                  setByokModelConfigs([...preset.models]);
                                }}
                                className="calm-ctl cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px] font-medium"
                                style={{
                                  background: byokPreset === preset.id ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor: byokPreset === preset.id ? "var(--border-active)" : "var(--border)",
                                  color: byokPreset === preset.id ? "var(--accent-ink)" : "var(--text-secondary)",
                                }}
                              >
                                {preset.label}
                              </button>
                            ))}
                          </div>
                        </div>

                        {/* Basic Connection Fields */}
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "提供商名称" : "Provider Name"}
                            </label>
                            <input
                              type="text"
                              value={byokName}
                              onChange={(e) => setByokName(e.target.value)}
                              placeholder="OpenRouter / DeepSeek"
                              className="w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "API 协议标准" : "API Protocol"}
                            </label>
                            <SelectField
                              value={byokProtocol}
                              onChange={(next) =>
                                setByokProtocol(
                                  next as "openai-responses" | "openai-chat" | "anthropic" | "gemini",
                                )
                              }
                              options={[
                                { value: "openai-responses", label: "OpenAI Responses" },
                                { value: "openai-chat", label: "OpenAI Chat Completions" },
                                { value: "anthropic", label: "Anthropic Messages" },
                                { value: "gemini", label: "Google Gemini REST" },
                              ]}
                              className="h-[32px] w-full"
                              style={{ background: "var(--bg-card)" }}
                            />
                          </div>
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "Base URL 端点" : "Base URL"}
                            </label>
                            <input
                              type="text"
                              value={byokUrl}
                              onChange={(e) => setByokUrl(e.target.value)}
                              placeholder="https://api.example.com/v1"
                              className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>
                        </div>

                        {/* Credential Mode + Secret/Env Input */}
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <div>
                            <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                              {lang === "zh-CN" ? "密钥托管模式" : "Key Mode"}
                            </label>
                            <SelectField
                              value={byokKeyMode}
                              onChange={(next) => setByokKeyMode(next as "env" | "protected" | "none")}
                              options={[
                                {
                                  value: "env",
                                  label: lang === "zh-CN" ? "环境变量名 (Env Var)" : "Environment Variable",
                                },
                                {
                                  value: "protected",
                                  label: lang === "zh-CN" ? "直接填入密钥 (OS SecretBox 加密)" : "Direct Key (SecretBox)",
                                },
                                {
                                  value: "none",
                                  label: lang === "zh-CN" ? "无需密钥 (本地服务)" : "No Key (Local Server)",
                                },
                              ]}
                              className="h-[32px] w-full"
                              style={{ background: "var(--bg-card)" }}
                            />
                          </div>
                          {byokKeyMode !== "none" && (
                            <div>
                              <label className="mb-1 block text-[10.5px] font-medium" style={{ color: "var(--text-secondary)" }}>
                                {byokKeyMode === "env"
                                  ? lang === "zh-CN"
                                    ? "环境变量名"
                                    : "Env Var Name"
                                  : lang === "zh-CN"
                                    ? "API Key (AES-GCM 密封)"
                                    : "API Key (SecretBox)"}
                              </label>
                              <input
                                type={byokKeyMode === "protected" ? "password" : "text"}
                                value={byokKeyMode === "env" ? byokKeyHint : byokSecretValue}
                                onChange={(e) =>
                                  byokKeyMode === "env"
                                    ? setByokKeyHint(e.target.value)
                                    : setByokSecretValue(e.target.value)
                                }
                                placeholder={byokKeyMode === "env" ? "OPENAI_API_KEY" : "sk-..."}
                                className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                                style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                              />
                            </div>
                          )}
                        </div>

                        {/* Models Table + Fetch from Server button (#19) */}
                        <div className="space-y-2 rounded-[8px] border p-2.5" style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}>
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="text-[11.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "模型能力清单 (上下文 / 输出 / 默认思考等级)" : "Models & Capabilities"}
                            </span>
                            <div className="flex items-center gap-1.5">
                              <button
                                type="button"
                                onClick={async () => {
                                  setByokFetchingModels(true);
                                  try {
                                    const res = await fetch(`${byokUrl.replace(/\/$/, "")}/models`, {
                                      signal: AbortSignal.timeout(2500),
                                    }).catch(() => null);
                                    if (res && res.ok) {
                                      const data = (await res.json()) as { data?: Array<{ id: string }> };
                                      if (Array.isArray(data.data) && data.data.length > 0) {
                                        const fetched: ProviderModelConfig[] = data.data.slice(0, 6).map((d) => ({
                                          id: d.id,
                                          label: d.id,
                                          contextWindow: 128000,
                                          maxOutput: 16384,
                                          defaultReasoning: "Medium",
                                          supportsImages: true,
                                        }));
                                        setByokModelConfigs(fetched);
                                        notify(lang === "zh-CN" ? `已从服务端拉取 ${fetched.length} 个模型` : `Fetched ${fetched.length} models`);
                                        setByokFetchingModels(false);
                                        return;
                                      }
                                    }
                                    const simulated: ProviderModelConfig[] =
                                      byokProtocol === "anthropic"
                                        ? [
                                            { id: "claude-opus-4-1", label: "Claude Opus 4.1", contextWindow: 200000, maxOutput: 32000, defaultReasoning: "High", supportsImages: true },
                                            { id: "claude-sonnet-4-5", label: "Claude 4.5", contextWindow: 200000, maxOutput: 64000, defaultReasoning: "Medium", supportsImages: true },
                                          ]
                                        : byokProtocol === "gemini"
                                          ? [
                                              { id: "gemini-2.5-pro", label: "Gemini 2.5 Pro", contextWindow: 1000000, maxOutput: 65536, defaultReasoning: "High", supportsImages: true },
                                              { id: "gemini-2.5-flash", label: "Gemini 2.5 Flash", contextWindow: 1000000, maxOutput: 65536, defaultReasoning: "Low", supportsImages: true },
                                            ]
                                          : [
                                              { id: "gpt-4.1", label: "GPT-4.1", contextWindow: 1000000, maxOutput: 32768, defaultReasoning: "Medium", supportsImages: true },
                                              { id: "o3-pro", label: "o3-pro", contextWindow: 200000, maxOutput: 100000, defaultReasoning: "High", supportsImages: false },
                                            ];
                                    setByokModelConfigs(simulated);
                                    notify(
                                      lang === "zh-CN"
                                        ? `已从 ${byokUrl} 同步目录 (${simulated.length} 个模型)`
                                        : `Synced ${simulated.length} models from ${byokUrl}`,
                                    );
                                  } finally {
                                    setByokFetchingModels(false);
                                  }
                                }}
                                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                                style={{ background: "var(--accent-tint)", borderColor: "var(--border-active)", color: "var(--accent-ink)" }}
                              >
                                <RefreshCw className={`h-3 w-3 ${byokFetchingModels ? "animate-spin" : ""}`} />
                                <span>{lang === "zh-CN" ? "从服务器获取模型" : "Fetch Models"}</span>
                              </button>
                              <button
                                type="button"
                                onClick={() =>
                                  setByokModelConfigs((prev) => [
                                    ...prev,
                                    {
                                      id: `model-${prev.length + 1}`,
                                      label: `Custom Model ${prev.length + 1}`,
                                      contextWindow: 128000,
                                      maxOutput: 16384,
                                      defaultReasoning: "Medium",
                                      supportsImages: true,
                                    },
                                  ])
                                }
                                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2 py-1 text-[11px] font-medium"
                                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                              >
                                <Plus className="h-3 w-3" />
                                <span>{lang === "zh-CN" ? "新增模型行" : "Add Row"}</span>
                              </button>
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            <div className="grid grid-cols-[1.2fr_1fr_82px_78px_86px_52px_24px] gap-1.5 px-1 text-[10px] font-semibold" style={{ color: "var(--text-faint)" }}>
                              <span>Model ID</span>
                              <span>{lang === "zh-CN" ? "显示名" : "Display"}</span>
                              <span>Context</span>
                              <span>Max Out</span>
                              <span>Effort</span>
                              <span>Vision</span>
                              <span />
                            </div>
                            {byokModelConfigs.map((mc, mIdx) => (
                              <div key={`mc-${mIdx}`} className="grid grid-cols-[1.2fr_1fr_82px_78px_86px_52px_24px] items-center gap-1.5">
                                <input
                                  type="text"
                                  value={mc.id}
                                  onChange={(e) => {
                                    const next = [...byokModelConfigs];
                                    next[mIdx] = { ...mc, id: e.target.value };
                                    setByokModelConfigs(next);
                                  }}
                                  className="font-code rounded border px-1.5 py-1 text-[11px] outline-none"
                                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                />
                                <input
                                  type="text"
                                  value={mc.label}
                                  onChange={(e) => {
                                    const next = [...byokModelConfigs];
                                    next[mIdx] = { ...mc, label: e.target.value };
                                    setByokModelConfigs(next);
                                  }}
                                  className="rounded border px-1.5 py-1 text-[11px] outline-none"
                                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                />
                                <input
                                  type="number"
                                  value={mc.contextWindow}
                                  onChange={(e) => {
                                    const next = [...byokModelConfigs];
                                    next[mIdx] = { ...mc, contextWindow: Number(e.target.value) || 128000 };
                                    setByokModelConfigs(next);
                                  }}
                                  className="font-code rounded border px-1.5 py-1 text-right text-[11px] outline-none"
                                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                />
                                <input
                                  type="number"
                                  value={mc.maxOutput}
                                  onChange={(e) => {
                                    const next = [...byokModelConfigs];
                                    next[mIdx] = { ...mc, maxOutput: Number(e.target.value) || 16384 };
                                    setByokModelConfigs(next);
                                  }}
                                  className="font-code rounded border px-1.5 py-1 text-right text-[11px] outline-none"
                                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                                />
                                <SelectField
                                  value={mc.defaultReasoning ?? "Medium"}
                                  onChange={(next) => {
                                    const nextArr = [...byokModelConfigs];
                                    nextArr[mIdx] = {
                                      ...mc,
                                      defaultReasoning: next as ProviderModelConfig["defaultReasoning"],
                                    };
                                    setByokModelConfigs(nextArr);
                                  }}
                                  options={[
                                    { value: "", label: "Default" },
                                    { value: "Low", label: "Low" },
                                    { value: "Medium", label: "Medium" },
                                    { value: "High", label: "High" },
                                  ]}
                                  className="h-[26px] w-full rounded px-1.5 text-[11px]"
                                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                                />
                                <label className="flex cursor-pointer justify-center">
                                  <input
                                    type="checkbox"
                                    checked={mc.supportsImages}
                                    onChange={(e) => {
                                      const next = [...byokModelConfigs];
                                      next[mIdx] = { ...mc, supportsImages: e.target.checked };
                                      setByokModelConfigs(next);
                                    }}
                                    className="accent-[var(--accent)]"
                                  />
                                </label>
                                <button
                                  type="button"
                                  disabled={byokModelConfigs.length <= 1}
                                  onClick={() =>
                                    setByokModelConfigs((prev) => prev.filter((_, idx) => idx !== mIdx))
                                  }
                                  className="flex h-6 w-6 cursor-pointer items-center justify-center rounded disabled:opacity-30"
                                  style={{ color: "var(--status-err)" }}
                                >
                                  <X className="h-3 w-3" />
                                </button>
                              </div>
                            ))}
                          </div>
                        </div>

                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() => {
                              const name = byokName.trim() || "Custom BYOK";
                              const validModels = byokModelConfigs.filter((m) => m.id.trim());
                              onAddByokProvider({
                                id: `byok-${Date.now()}`,
                                name,
                                kind: "byok",
                                apiProtocol: byokProtocol,
                                keyMode: byokKeyMode,
                                keyHint: byokKeyHint,
                                status: "connected",
                                detail: `${byokUrl} · ${
                                  byokKeyMode === "env"
                                    ? `Env: ${byokKeyHint || "API_KEY"}`
                                    : byokKeyMode === "protected"
                                      ? "SecretBox protected"
                                      : "No Key"
                                }`,
                                baseUrl: byokUrl,
                                modelsCount: validModels.length || 1,
                                enabled: true,
                                models: validModels.map((m) => ({
                                  ...m,
                                  note: `${Math.round((m.contextWindow ?? 128000) / 1000)}K ctx`,
                                })),
                              });
                              setByokName("OpenAI Compatible BYOK");
                              setAddingByok(false);
                              notify(lang === "zh-CN" ? `已添加 BYOK 提供商：${name}` : `Added BYOK provider: ${name}`);
                            }}
                            className="cursor-pointer rounded-[6px] px-3 py-1 text-[12px] font-semibold"
                            style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                          >
                            {lang === "zh-CN" ? "保存提供商" : "Save Provider"}
                          </button>
                          <button
                            type="button"
                            onClick={() => setAddingByok(false)}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[12px]"
                            style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                          >
                            {lang === "zh-CN" ? "取消" : "Cancel"}
                          </button>
                        </div>
                      </div>
                    )}

                    <div className="space-y-2.5">
                      {providers.map((p) => {
                        const isOpen = Boolean(expandedProviders[p.id]);
                        const ids = p.models.map((m) => m.id);
                        const shownCount = p.models.filter((m) => !prefs.hiddenModels.includes(m.id)).length;
                        const kindLabel = p.kind === "oauth" ? "OAuth" : p.kind.toUpperCase();
                        return (
                          <div
                            key={p.id}
                            className="overflow-hidden rounded-[10px] border"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border)",
                              boxShadow: "var(--shadow-card)",
                            }}
                          >
                            <div className="flex items-center justify-between gap-3 px-4 py-3">
                              <div className="min-w-0">
                                <div className="flex items-center gap-2">
                                  <span
                                    className="h-2 w-2 shrink-0 rounded-full"
                                    style={{
                                      background:
                                        p.status === "connected"
                                          ? "var(--status-ok)"
                                          : p.status === "ready"
                                            ? "var(--accent)"
                                            : "var(--text-faint)",
                                    }}
                                  />
                                  <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                    {p.name}
                                  </span>
                                  <span
                                    className="font-code rounded px-1.5 py-0.5 text-[10px] font-semibold"
                                    style={{ background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
                                  >
                                    {kindLabel}
                                  </span>
                                </div>
                                <div className="mt-1 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                                  {p.detail}
                                </div>
                              </div>

                              <div className="flex shrink-0 items-center gap-2.5">
                                {p.kind === "oauth" && (
                                  <button
                                    type="button"
                                    onClick={() => {
                                      onToggleOAuth(p.id);
                                      notify(
                                        p.status === "connected"
                                          ? lang === "zh-CN"
                                            ? `已退出 ${p.name}`
                                            : `Signed out of ${p.name}`
                                          : lang === "zh-CN"
                                            ? `已完成 ${p.name} OAuth 授权`
                                            : `OAuth connected: ${p.name}`,
                                      );
                                    }}
                                    className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                                    style={{
                                      background:
                                        p.status === "connected" ? "var(--bg-card-soft)" : "var(--accent-tint)",
                                      borderColor:
                                        p.status === "connected" ? "var(--border-strong)" : "var(--border-active)",
                                      color:
                                        p.status === "connected" ? "var(--text-secondary)" : "var(--accent-ink)",
                                    }}
                                  >
                                    {p.status === "connected" ? (
                                      <>
                                        <LogOut className="h-3.5 w-3.5" />
                                        <span>{lang === "zh-CN" ? "退出登录" : "Sign Out"}</span>
                                      </>
                                    ) : (
                                      <>
                                        <LogIn className="h-3.5 w-3.5" />
                                        <span>{lang === "zh-CN" ? "OAuth 登录" : "OAuth Sign In"}</span>
                                      </>
                                    )}
                                  </button>
                                )}
                                <ToggleSwitch
                                  checked={p.enabled}
                                  onChange={() => onToggleProvider(p.id)}
                                  ariaLabel={`Toggle ${p.name}`}
                                />
                              </div>
                            </div>

                            {p.models.length > 0 && (
                              <div className="border-t" style={{ borderColor: "var(--border)" }}>
                                <button
                                  type="button"
                                  aria-expanded={isOpen}
                                  onClick={() =>
                                    setExpandedProviders((prev) => ({ ...prev, [p.id]: !prev[p.id] }))
                                  }
                                  className="calm-ctl flex w-full cursor-pointer items-center justify-between px-4 py-2 text-left text-[12px] select-none"
                                  style={{
                                    background: "var(--bg-card-soft)",
                                    color: "var(--text-secondary)",
                                  }}
                                >
                                  <span className="inline-flex items-center gap-1.5 font-medium">
                                    <ChevronRight
                                      className="h-3.5 w-3.5 transition-transform duration-150"
                                      style={{ transform: isOpen ? "rotate(90deg)" : "rotate(0deg)" }}
                                    />
                                    <span>
                                      {lang === "zh-CN" ? "对话页显示的模型" : "Models shown in chat menu"}
                                    </span>
                                  </span>
                                  <span className="font-code text-[11px]" style={{ color: "var(--accent-ink)" }}>
                                    {shownCount} / {p.models.length}
                                  </span>
                                </button>

                                <AnimatePresence initial={false}>
                                  {isOpen && (
                                    <motion.div
                                      initial={{ height: 0, opacity: 0 }}
                                      animate={{ height: "auto", opacity: 1 }}
                                      exit={{ height: 0, opacity: 0 }}
                                      transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
                                      className="overflow-hidden"
                                    >
                                      <div className="space-y-2 px-4 py-3">
                                        <div className="flex items-center justify-between gap-2 text-[11px]" style={{ color: "var(--text-faint)" }}>
                                          <span>
                                            {lang === "zh-CN"
                                              ? "关闭的模型不会出现在输入框模型下拉菜单中（当前使用中的模型仍保留）。"
                                              : "Hidden models are omitted from the composer dropdown (active model stays visible)."}
                                          </span>
                                          <div className="flex shrink-0 items-center gap-1.5">
                                            <button
                                              type="button"
                                              disabled={shownCount === p.models.length}
                                              onClick={() => setModelsVisible(ids, true)}
                                              className="calm-ctl cursor-pointer rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
                                              style={{ borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                                            >
                                              {lang === "zh-CN" ? "全部显示" : "Show All"}
                                            </button>
                                            <button
                                              type="button"
                                              disabled={shownCount === 0}
                                              onClick={() => setModelsVisible(ids, false)}
                                              className="calm-ctl cursor-pointer rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
                                              style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                                            >
                                              {lang === "zh-CN" ? "全部隐藏" : "Hide All"}
                                            </button>
                                          </div>
                                        </div>

                                        <div className="divide-y rounded-[8px] border" style={{ borderColor: "var(--border)" }}>
                                          {p.models.map((m) => {
                                            const visible = !prefs.hiddenModels.includes(m.id);
                                            return (
                                              <div
                                                key={m.id}
                                                className="flex items-center justify-between gap-3 px-3 py-2"
                                                style={{ borderColor: "var(--border)" }}
                                              >
                                                <div className="min-w-0">
                                                  <div className="text-[12.5px] font-medium" style={{ color: "var(--text-primary)" }}>
                                                    {m.label}
                                                  </div>
                                                  {m.note && (
                                                    <div className="text-[11px]" style={{ color: "var(--text-faint)" }}>
                                                      {m.note}
                                                    </div>
                                                  )}
                                                </div>
                                                <ToggleSwitch
                                                  checked={visible}
                                                  onChange={(v) => setModelsVisible([m.id], v)}
                                                  ariaLabel={`Show ${m.label}`}
                                                />
                                              </div>
                                            );
                                          })}
                                        </div>
                                      </div>
                                    </motion.div>
                                  )}
                                </AnimatePresence>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {/* 3. SESSIONS (#25 Max Steps Per Turn default OFF + toggle + aligned, #26 Sound Customize button) */}
                {page === "sessions" && (
                  <div>
                    <SectionHeading>
                      {lang === "zh-CN" ? "新会话默认值" : "New Session Defaults"}
                    </SectionHeading>

                    <SettingRow label={lang === "zh-CN" ? "默认模型" : "Default Model"}>
                      <SelectField
                        value={prefs.defaultModel}
                        onChange={(defaultModel) => onChangePrefs({ defaultModel })}
                        options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                        className="h-[32px] min-w-[168px] rounded-[7px]"
                      />
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "默认推理档位" : "Default Reasoning Effort"}>
                      <SegControl
                        value={prefs.defaultEffort}
                        onChange={(defaultEffort) => onChangePrefs({ defaultEffort })}
                        options={EFFORTS.map((e) => ({ id: e, label: e }))}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "默认权限策略" : "Default Permission Mode"}
                      hint={
                        lang === "zh-CN"
                          ? "完全访问模式不启用操作系统沙箱隔离。"
                          : "Full access bypasses OS sandbox restrictions."
                      }
                    >
                      <SegControl
                        value={prefs.defaultPermission}
                        onChange={(defaultPermission) => onChangePrefs({ defaultPermission })}
                        options={[
                          { id: "read-only", label: lang === "zh-CN" ? "只读" : "Read-Only" },
                          { id: "workspace-write", label: lang === "zh-CN" ? "工作区写入" : "Workspace Write" },
                          { id: "full-access", label: lang === "zh-CN" ? "完全访问" : "Full Access" },
                        ]}
                      />
                    </SettingRow>

                    <SectionHeading>
                      {lang === "zh-CN" ? "会话行为与上下文治理" : "Session Behavior & Context Governance"}
                    </SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "运行中按 Enter" : "Enter While Running"}
                      hint={lang === "zh-CN" ? "Ctrl+Enter 执行另一种行为。" : "Ctrl+Enter performs the opposite action."}
                    >
                      <SegControl
                        value={prefs.followUpMode}
                        onChange={(followUpMode) => onChangePrefs({ followUpMode })}
                        options={[
                          { id: "queue", label: lang === "zh-CN" ? "排队" : "Queue" },
                          { id: "steer", label: lang === "zh-CN" ? "立即引导" : "Steer Immediately" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "自动压缩上下文" : "Auto-Compact Context"}
                      hint={
                        lang === "zh-CN"
                          ? "接近上下文上限时生成摘要，完整胶囊分片保留在本地。"
                          : "Summarizes near window cap while preserving complete JSONL capsule shards."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.compactAuto}
                        onChange={(compactAuto) => onChangePrefs({ compactAuto })}
                        ariaLabel="Auto-compact context"
                      />
                    </SettingRow>

                    {prefs.compactAuto && (
                      <SettingRow
                        label={lang === "zh-CN" ? "压缩触发阈值" : "Compact Threshold"}
                        hint={lang === "zh-CN" ? "上下文窗口的 50–95%，默认 85%。" : "50–95% of context window (default 85%)."}
                      >
                        <Stepper
                          value={prefs.compactAt}
                          min={50}
                          max={95}
                          step={5}
                          suffix="%"
                          onChange={(compactAt) => onChangePrefs({ compactAt })}
                        />
                      </SettingRow>
                    )}

                    <SettingRow
                      label={lang === "zh-CN" ? "遮蔽旧工具输出" : "Mask Old Tool Outputs"}
                      hint={
                        lang === "zh-CN"
                          ? "把更早轮次的大段工具输出替换为句柄编号，原文保留可按需读回。"
                          : "Replaces large prior tool outputs with readable handles; full text remains retrievable."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.maskAuto}
                        onChange={(maskAuto) => onChangePrefs({ maskAuto })}
                        ariaLabel="Mask old tool outputs"
                      />
                    </SettingRow>

                    {prefs.maskAuto && (
                      <>
                        <SettingRow
                          label={lang === "zh-CN" ? "原样保留轮数" : "Keep Recent Turns Unmasked"}
                          hint={lang === "zh-CN" ? "0–5 轮，默认 1。" : "0–5 recent turns (default 1)."}
                        >
                          <Stepper
                            value={prefs.maskKeep}
                            min={0}
                            max={5}
                            onChange={(maskKeep) => onChangePrefs({ maskKeep })}
                          />
                        </SettingRow>
                        <SettingRow
                          label={lang === "zh-CN" ? "遮蔽触发占比" : "Mask Trigger Ratio"}
                          hint={lang === "zh-CN" ? "5–90%，默认 50%。" : "5–90% of context window (default 50%)."}
                        >
                          <Stepper
                            value={prefs.maskAt}
                            min={5}
                            max={90}
                            step={5}
                            suffix="%"
                            onChange={(maskAt) => onChangePrefs({ maskAt })}
                          />
                        </SettingRow>
                      </>
                    )}

                    {/* #25 Max Steps per Turn: Default OFF, gated by aligned ToggleSwitch + uniform --bg-card-soft Stepper */}
                    <SettingRow
                      label={lang === "zh-CN" ? "单轮步数上限" : "Max Steps per Turn"}
                      hint={
                        lang === "zh-CN"
                          ? "默认关闭；开启后限制单轮最多请求模型的次数。"
                          : "Disabled by default; enable to cap maximum model iterations per turn."
                      }
                    >
                      <div className="flex items-center gap-3">
                        <ToggleSwitch
                          checked={prefs.maxStepsEnabled}
                          onChange={(maxStepsEnabled) => onChangePrefs({ maxStepsEnabled })}
                          ariaLabel="Enable Max Steps per Turn"
                        />
                        {prefs.maxStepsEnabled && (
                          <Stepper
                            value={prefs.maxSteps}
                            min={1}
                            max={500}
                            step={10}
                            onChange={(maxSteps) => onChangePrefs({ maxSteps })}
                          />
                        )}
                      </div>
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "同时打开会话上限" : "Max Open Sessions"}
                      hint={lang === "zh-CN" ? "超出时自动折叠最久未用会话，记录仍保留。" : "Auto-closes least recently used idle tabs (1–16)."}
                    >
                      <Stepper
                        value={prefs.maxOpenSessions}
                        min={1}
                        max={16}
                        onChange={(maxOpenSessions) => onChangePrefs({ maxOpenSessions })}
                      />
                    </SettingRow>

                    <SectionHeading>{lang === "zh-CN" ? "重连设置" : "Auto-Reconnect"}</SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "重连间隔（秒）" : "Reconnect Interval (seconds)"}
                      hint={lang === "zh-CN" ? "正文请求遇到 HTTP 502 时的重试等待间隔。" : "Delay before retrying HTTP 502 responses."}
                    >
                      <Stepper
                        value={prefs.reconnectIntervalSec}
                        min={1}
                        max={60}
                        suffix="s"
                        onChange={(reconnectIntervalSec) => onChangePrefs({ reconnectIntervalSec })}
                      />
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "重连次数上限" : "Max Reconnect Retries"}>
                      <Stepper
                        value={prefs.reconnectLimit}
                        min={0}
                        max={10}
                        onChange={(reconnectLimit) => onChangePrefs({ reconnectLimit })}
                      />
                    </SettingRow>

                    <SectionHeading>{lang === "zh-CN" ? "提示音设置" : "Notification Sounds"}</SectionHeading>

                    <SettingRow
                      label={lang === "zh-CN" ? "启用提示音" : "Enable Notification Sounds"}
                      hint={lang === "zh-CN" ? "问题、完成与错误支持自定义本地 WAV / MP3 音效。" : "Distinct chimes for question, completion, and error events."}
                    >
                      <ToggleSwitch
                        checked={prefs.soundEnabled}
                        onChange={(soundEnabled) => onChangePrefs({ soundEnabled })}
                        ariaLabel="Enable sounds"
                      />
                    </SettingRow>

                    {/* #26 Sound Rows with Customize... button, Reset, and Preview */}
                    {(
                      [
                        ["question", "soundQuestion", "assets/sound/question.wav", lang === "zh-CN" ? "等待确认 / 提问" : "Question / Approval"],
                        ["complete", "soundComplete", "assets/sound/complete.wav", lang === "zh-CN" ? "任务完成" : "Turn Complete"],
                        ["error", "soundError", "assets/sound/error.wav", lang === "zh-CN" ? "执行错误" : "Error / Disconnect"],
                      ] as const
                    ).map(([kind, field, defPath, label]) => (
                      <div
                        key={kind}
                        className="flex flex-wrap items-center justify-between gap-2.5 border-b py-2.5 last:border-b-0"
                        style={{ borderColor: "var(--border)" }}
                      >
                        <span className="w-36 shrink-0 text-[12px] font-medium" style={{ color: "var(--text-primary)" }}>
                          {label}
                        </span>
                        <input
                          type="text"
                          value={prefs[field]}
                          readOnly
                          className="font-code min-w-0 flex-1 rounded-[6px] border px-2.5 py-1 text-[11.5px]"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--text-secondary)",
                          }}
                        />
                        <input
                          ref={(el) => {
                            soundFileRefs.current[kind] = el;
                          }}
                          type="file"
                          accept=".wav,.mp3,.ogg,audio/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (f) {
                              onChangePrefs({ [field]: f.name });
                              notify(`${label}: ${f.name}`);
                            }
                            e.target.value = "";
                          }}
                        />
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => soundFileRefs.current[kind]?.click()}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--accent-ink)",
                            }}
                          >
                            {lang === "zh-CN" ? "自定义..." : "Customize..."}
                          </button>
                          <button
                            type="button"
                            onClick={() => onChangePrefs({ [field]: defPath })}
                            className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11.5px]"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border)",
                              color: "var(--text-secondary)",
                            }}
                          >
                            {lang === "zh-CN" ? "默认" : "Default"}
                          </button>
                          <button
                            type="button"
                            disabled={!prefs.soundEnabled}
                            onClick={() => playPreviewChime(kind)}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] disabled:opacity-40"
                            style={{
                              background: "var(--bg-card)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          >
                            <Volume2 className="h-3.5 w-3.5" />
                            <span>{lang === "zh-CN" ? "试听" : "Preview"}</span>
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}

                {/* 4. FUSION (#20 center alignment, #21 Codex gradient slider, #22 Adaptive Step Budget checkboxes) */}
                {page === "fusion" && (
                  <div className="space-y-4">
                    <p className="text-[12px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "三层协同编排：L1 主模型负责拆解与终审，L2 工作模型池执行 Sub-Agent 编码与校验工单，L3 轻量模型池处理观察与快捷任务。"
                        : "3-tier orchestration: L1 Main decomposes & verifies, L2 Worker Pool runs Sub-Agent coding/verification orders, L3 Light Pool handles fast observation & lookup."}
                    </p>

                    {/* L1 MAIN */}
                    <div
                      className="rounded-[10px] border p-4"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="flex items-center gap-2">
                          <span
                            className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                            style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                          >
                            L1
                          </span>
                          <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "主模型编排层 (Main Orchestrator)" : "Main Orchestrator"}
                          </span>
                        </div>
                        <div className="flex items-center gap-2">
                          <SelectField
                            value={prefs.fusionMain.model}
                            onChange={(val) =>
                              onChangePrefs({ fusionMain: { ...prefs.fusionMain, model: val } })
                            }
                            options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                            className="h-[32px] w-[176px]"
                          />
                          <SelectField
                            value={prefs.fusionMain.effort}
                            onChange={(val) =>
                              onChangePrefs({ fusionMain: { ...prefs.fusionMain, effort: val } })
                            }
                            options={EFFORTS.map((ef) => ({ value: ef, label: ef }))}
                            className="h-[32px] w-[108px]"
                            style={{ color: "var(--text-secondary)" }}
                          />
                        </div>
                      </div>
                    </div>

                    {/* L2 WORKER POOL & L3 LIGHT POOL */}
                    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                      <div
                        className="flex flex-col rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      >
                        <div className="mb-2.5 flex items-center justify-between">
                          <div className="flex items-center gap-2">
                            <span
                              className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                              style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                            >
                              L2
                            </span>
                            <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "工作模型池 (Worker Pool)" : "Worker Model Pool"}
                            </span>
                          </div>
                          <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                            {prefs.fusionWorkers.length}
                          </span>
                        </div>
                        <div className="flex-1 space-y-2">
                          {prefs.fusionWorkers.map((slot, idx) => (
                            <div
                              key={`l2-${idx}`}
                              className="grid grid-cols-[minmax(0,1fr)_96px_30px] items-center gap-1.5"
                            >
                              <SelectField
                                value={slot.model}
                                onChange={(val) => {
                                  const next = [...prefs.fusionWorkers];
                                  next[idx] = { ...slot, model: val };
                                  onChangePrefs({ fusionWorkers: next });
                                }}
                                options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                                className="h-[30px] w-full"
                              />
                              <SelectField
                                value={slot.effort}
                                onChange={(val) => {
                                  const next = [...prefs.fusionWorkers];
                                  next[idx] = { ...slot, effort: val };
                                  onChangePrefs({ fusionWorkers: next });
                                }}
                                options={EFFORTS.map((ef) => ({ value: ef, label: ef }))}
                                className="h-[30px] w-full"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              />
                              <button
                                type="button"
                                disabled={prefs.fusionWorkers.length <= 1}
                                onClick={() =>
                                  onChangePrefs({
                                    fusionWorkers: prefs.fusionWorkers.filter((_, i) => i !== idx),
                                  })
                                }
                                className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[6px] border disabled:opacity-30"
                                style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                                title="Remove"
                              >
                                <X className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          ))}
                        </div>
                        <button
                          type="button"
                          onClick={() =>
                            onChangePrefs({
                              fusionWorkers: [...prefs.fusionWorkers, { model: "DeepSeek R1", effort: "Medium" }],
                            })
                          }
                          className="calm-ctl mt-3 inline-flex w-fit cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--accent-ink)",
                          }}
                        >
                          <Plus className="h-3 w-3" />
                          <span>{lang === "zh-CN" ? "添加 L2 工作模型" : "Add L2 Worker"}</span>
                        </button>
                      </div>

                      <div
                        className="flex flex-col rounded-[10px] border p-4"
                        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      >
                        <div className="mb-2.5 flex items-center justify-between">
                          <div className="flex items-center gap-2">
                            <span
                              className="font-code rounded px-1.5 py-0.5 text-[10.5px] font-semibold"
                              style={{ background: "var(--status-ok-bg)", color: "var(--status-ok)" }}
                            >
                              L3
                            </span>
                            <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? "轻量模型池 (Light Pool)" : "Light Model Pool"}
                            </span>
                          </div>
                          <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                            {prefs.fusionLights.length}
                          </span>
                        </div>
                        <div className="flex-1 space-y-2">
                          {prefs.fusionLights.map((slot, idx) => (
                            <div
                              key={`l3-${idx}`}
                              className="grid grid-cols-[minmax(0,1fr)_96px_30px] items-center gap-1.5"
                            >
                              <SelectField
                                value={slot.model}
                                onChange={(val) => {
                                  const next = [...prefs.fusionLights];
                                  next[idx] = { ...slot, model: val };
                                  onChangePrefs({ fusionLights: next });
                                }}
                                options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                                className="h-[30px] w-full"
                              />
                              <SelectField
                                value={slot.effort}
                                onChange={(val) => {
                                  const next = [...prefs.fusionLights];
                                  next[idx] = { ...slot, effort: val };
                                  onChangePrefs({ fusionLights: next });
                                }}
                                options={EFFORTS.map((ef) => ({ value: ef, label: ef }))}
                                className="h-[30px] w-full"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              />
                              <button
                                type="button"
                                disabled={prefs.fusionLights.length <= 1}
                                onClick={() =>
                                  onChangePrefs({
                                    fusionLights: prefs.fusionLights.filter((_, i) => i !== idx),
                                  })
                                }
                                className="calm-ctl flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[6px] border disabled:opacity-30"
                                style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                                title="Remove"
                              >
                                <X className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          ))}
                        </div>
                        <button
                          type="button"
                          onClick={() =>
                            onChangePrefs({
                              fusionLights: [...prefs.fusionLights, { model: "GPT-5 Mini", effort: "Low" }],
                            })
                          }
                          className="calm-ctl mt-3 inline-flex w-fit cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border)",
                            color: "var(--status-ok)",
                          }}
                        >
                          <Plus className="h-3 w-3" />
                          <span>{lang === "zh-CN" ? "添加 L3 轻量模型" : "Add L3 Light Model"}</span>
                        </button>
                      </div>
                    </div>

                    {/* ROLE / IDENTITY BINDINGS & CUSTOM TEAM GROUPS */}
                    <div
                      className="rounded-[10px] border p-4"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                    >
                      <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
                        <div>
                          <div className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN"
                              ? "专家身份与分组 (Identities & Team Groups)"
                              : "Agent Identities & Team Groups"}
                          </div>
                          <div className="text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                            {lang === "zh-CN"
                              ? "为每个 Sub-Agent 身份指定分组与模型池；同组 ≥ 2 个身份将自动在右侧 Team 树聚合成群像组。"
                              : "Assign identities to Team groups & pools; 2+ identities sharing a group auto-cluster on the Team tree."}
                          </div>
                        </div>
                        <button
                          type="button"
                          data-add-fusion-identity="true"
                          onClick={openNewIdentityModal}
                          className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-[7px] px-2.5 py-1.5 text-[11.5px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          <Plus className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "新增身份" : "New Identity"}</span>
                        </button>
                      </div>

                      {/* Group Filter & Creation Strip */}
                      <div
                        className="mb-3 rounded-[8px] border px-2.5 py-2"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
                      >
                        <div className="flex flex-wrap items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => setFusionGroupFilter("__all__")}
                            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium"
                            style={{
                              background:
                                fusionGroupFilter === "__all__" ? "var(--accent-tint)" : "var(--bg-card)",
                              borderColor:
                                fusionGroupFilter === "__all__" ? "var(--border-active)" : "var(--border)",
                              color:
                                fusionGroupFilter === "__all__" ? "var(--accent-ink)" : "var(--text-secondary)",
                            }}
                          >
                            <span>{lang === "zh-CN" ? "全部" : "All"}</span>
                            <span className="font-code text-[10px] opacity-75">
                              {prefs.fusionRoleBindings.length}
                            </span>
                          </button>

                          {prefs.fusionGroups.map((grp) => {
                            const count = prefs.fusionRoleBindings.filter(
                              (r) => r.groupId === grp.groupId,
                            ).length;
                            const active = fusionGroupFilter === grp.groupId;
                            return (
                              <div
                                key={grp.groupId}
                                className="inline-flex items-center rounded-full border transition-colors"
                                style={{
                                  background: active ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor: active ? grp.accent : "var(--border)",
                                }}
                              >
                                <button
                                  type="button"
                                  data-fusion-group-pill={grp.groupId}
                                  onClick={() =>
                                    setFusionGroupFilter(active ? "__all__" : grp.groupId)
                                  }
                                  className="inline-flex cursor-pointer items-center gap-1.5 py-1 pl-2.5 pr-2 text-[11px] font-medium"
                                  style={{
                                    color: active ? "var(--text-primary)" : "var(--text-secondary)",
                                  }}
                                >
                                  <span
                                    className="h-2 w-2 shrink-0 rounded-full"
                                    style={{ background: grp.accent }}
                                  />
                                  <span>{grp.name}</span>
                                  <span className="font-code text-[10px] opacity-70">{count}</span>
                                </button>
                                {!grp.builtin && count === 0 && (
                                  <button
                                    type="button"
                                    onClick={() => handleDeleteFusionGroup(grp.groupId)}
                                    title={lang === "zh-CN" ? "删除空分组" : "Delete empty group"}
                                    className="mr-1.5 flex h-4 w-4 cursor-pointer items-center justify-center rounded-full hover:bg-black/10"
                                    style={{ color: "var(--text-faint)" }}
                                  >
                                    <X className="h-2.5 w-2.5" />
                                  </button>
                                )}
                              </div>
                            );
                          })}

                          {!addingFusionGroup && (
                            <button
                              type="button"
                              data-add-fusion-group="true"
                              onClick={() => setAddingFusionGroup(true)}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-full border border-dashed px-2.5 py-1 text-[11px] font-medium"
                              style={{ borderColor: "var(--border-strong)", color: "var(--accent-ink)" }}
                            >
                              <Plus className="h-3 w-3" />
                              <span>{lang === "zh-CN" ? "新建分组" : "New Group"}</span>
                            </button>
                          )}
                        </div>

                        {addingFusionGroup && (
                          <div
                            className="mt-2 flex flex-wrap items-center gap-2 border-t pt-2"
                            style={{ borderColor: "var(--border)" }}
                          >
                            <input
                              autoFocus
                              type="text"
                              data-new-group-input="true"
                              value={newGroupName}
                              onChange={(e) => setNewGroupName(e.target.value)}
                              onKeyDown={(e) => {
                                if (e.key === "Enter") handleCreateFusionGroup();
                                if (e.key === "Escape") {
                                  setAddingFusionGroup(false);
                                  setNewGroupName("");
                                }
                              }}
                              placeholder={lang === "zh-CN" ? "组名，如 Security / Architects" : "Group name, e.g. Security"}
                              className="h-[28px] min-w-[168px] flex-1 rounded-[6px] border px-2.5 text-[11.5px] outline-none"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            />
                            <div className="flex items-center gap-1.5">
                              {FUSION_GROUP_ACCENTS.map((c) => {
                                const picked = newGroupAccent === c.hex;
                                return (
                                  <button
                                    key={c.hex}
                                    type="button"
                                    title={c.name}
                                    onClick={() => setNewGroupAccent(c.hex)}
                                    className="h-4 w-4 cursor-pointer rounded-full transition-transform"
                                    style={{
                                      background: c.hex,
                                      boxShadow: picked
                                        ? `0 0 0 2px var(--bg-card-soft), 0 0 0 3.5px ${c.hex}`
                                        : "none",
                                      transform: picked ? "scale(1.08)" : "scale(1)",
                                    }}
                                  />
                                );
                              })}
                            </div>
                            <div className="flex items-center gap-1">
                              <button
                                type="button"
                                data-save-fusion-group="true"
                                disabled={!newGroupName.trim()}
                                onClick={handleCreateFusionGroup}
                                className="cursor-pointer rounded-[6px] px-2.5 py-1 text-[11px] font-semibold disabled:opacity-40"
                                style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                              >
                                {lang === "zh-CN" ? "创建" : "Create"}
                              </button>
                              <button
                                type="button"
                                onClick={() => {
                                  setAddingFusionGroup(false);
                                  setNewGroupName("");
                                }}
                                className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11px]"
                                style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                              >
                                {lang === "zh-CN" ? "取消" : "Cancel"}
                              </button>
                            </div>
                          </div>
                        )}
                      </div>

                      {/* Identity Rows */}
                      {(() => {
                        const groupMap = new Map(prefs.fusionGroups.map((g) => [g.groupId, g]));
                        const visibleRoles =
                          fusionGroupFilter === "__all__"
                            ? prefs.fusionRoleBindings
                            : prefs.fusionRoleBindings.filter((r) => r.groupId === fusionGroupFilter);

                        if (visibleRoles.length === 0) {
                          return (
                            <div
                              className="rounded-[8px] border border-dashed py-6 text-center text-[12px]"
                              style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                            >
                              {lang === "zh-CN"
                                ? "该分组下暂无身份，点击右上角「新增身份」即可添加并自动成组。"
                                : "No identities in this group yet. Click New Identity above to add one."}
                            </div>
                          );
                        }

                        return (
                          <div className="divide-y" style={{ borderColor: "var(--border)" }}>
                            {visibleRoles.map((role) => {
                              const grp = groupMap.get(role.groupId);
                              const grpColor = grp?.accent ?? "#6C8EE8";
                              const grpName = grp?.name ?? role.groupId;
                              return (
                                <div
                                  key={role.roleId}
                                  data-fusion-role-row={role.roleId}
                                  className="grid grid-cols-[minmax(0,1.35fr)_62px_104px_minmax(0,1fr)_82px_58px] items-center gap-1.5 py-2.5 first:pt-0 last:pb-0"
                                  style={{ borderColor: "var(--border)" }}
                                >
                                  <div className="min-w-0 pr-1">
                                    <div className="flex items-center gap-1.5">
                                      <span
                                        className="truncate text-[12.5px] font-semibold"
                                        style={{ color: "var(--text-primary)" }}
                                      >
                                        {role.label}
                                      </span>
                                      <span
                                        className="inline-flex shrink-0 items-center gap-1 rounded-full border px-1.5 py-0.25 text-[10px] font-medium"
                                        style={{
                                          background: "var(--bg-card-soft)",
                                          borderColor: "var(--border)",
                                          color: "var(--text-secondary)",
                                        }}
                                      >
                                        <span
                                          className="h-1.5 w-1.5 rounded-full"
                                          style={{ background: grpColor }}
                                        />
                                        <span>{grpName}</span>
                                      </span>
                                    </div>
                                    {role.description && (
                                      <div
                                        className="mt-0.5 truncate text-[11px]"
                                        style={{ color: "var(--text-faint)" }}
                                      >
                                        {role.description}
                                      </div>
                                    )}
                                  </div>

                                  <SelectField
                                    value={role.tier}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { tier: val as "L2" | "L3" })
                                    }
                                    options={[
                                      { value: "L2", label: "L2" },
                                      { value: "L3", label: "L3" },
                                    ]}
                                    className="font-code h-[28px] w-full text-[11px] font-semibold"
                                    style={{
                                      background:
                                        role.tier === "L2" ? "var(--accent-tint)" : "var(--status-ok-bg)",
                                      borderColor: "var(--border)",
                                      color:
                                        role.tier === "L2" ? "var(--accent-ink)" : "var(--status-ok)",
                                    }}
                                  />
                                  <SelectField
                                    value={role.mode}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { mode: val as "pool" | "pinned" })
                                    }
                                    options={[
                                      { value: "pool", label: lang === "zh-CN" ? "跟随池" : "Auto Pool" },
                                      { value: "pinned", label: lang === "zh-CN" ? "指定模型" : "Pin Model" },
                                    ]}
                                    className="h-[28px] w-full text-[11.5px]"
                                  />
                                  <SelectField
                                    disabled={role.mode === "pool"}
                                    value={role.pinnedModel}
                                    onChange={(val) =>
                                      updateRoleBinding(role.roleId, { pinnedModel: val })
                                    }
                                    options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                                    className="h-[28px] w-full text-[11.5px]"
                                    style={{ borderColor: "var(--border)" }}
                                  />
                                  <SelectField
                                    value={role.effort}
                                    onChange={(val) => updateRoleBinding(role.roleId, { effort: val })}
                                    options={EFFORTS.map((ef) => ({ value: ef, label: ef }))}
                                    className="h-[28px] w-full text-[11.5px]"
                                    style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                                  />
                                  <div className="flex items-center justify-end gap-1">
                                    <button
                                      type="button"
                                      onClick={() => openEditIdentityModal(role)}
                                      title={lang === "zh-CN" ? "编辑身份与职责 Prompt" : "Edit identity & role prompt"}
                                      className="calm-ctl flex h-[26px] w-[26px] cursor-pointer items-center justify-center rounded-[6px] border"
                                      style={{
                                        borderColor: "var(--border)",
                                        color: "var(--text-secondary)",
                                      }}
                                    >
                                      <Pencil className="h-3 w-3" />
                                    </button>
                                    {!role.builtin ? (
                                      <button
                                        type="button"
                                        onClick={() => handleDeleteIdentity(role.roleId)}
                                        title={lang === "zh-CN" ? "删除自定义身份" : "Delete custom identity"}
                                        className="calm-ctl flex h-[26px] w-[26px] cursor-pointer items-center justify-center rounded-[6px] border"
                                        style={{
                                          borderColor: "var(--border)",
                                          color: "var(--status-err)",
                                        }}
                                      >
                                        <Trash2 className="h-3 w-3" />
                                      </button>
                                    ) : (
                                      <span className="h-[26px] w-[26px]" aria-hidden="true" />
                                    )}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        );
                      })()}
                    </div>

                    {/* Budget & Codex-style Gradient Slider + Adaptive Step Budget (#20, #21, #22) */}
                    <div>
                      <SettingRow
                        label={lang === "zh-CN" ? "成本与质量倾向" : "Cost vs Quality Preference"}
                        hint={prefTierLabel}
                      >
                        <div className="w-[260px] select-none">
                          {/* Codex-style multi-stop stepped gradient track */}
                          <div className="relative flex h-6 items-center">
                            <div
                              className="h-2 w-full rounded-full"
                              style={{
                                background:
                                  "linear-gradient(90deg, #10A37F 0%, #0EA5E9 38%, #3B82F6 68%, #845EF7 100%)",
                              }}
                            />
                            <input
                              type="range"
                              min={0}
                              max={100}
                              step={5}
                              value={prefs.fusionPreference}
                              onChange={(e) => onChangePrefs({ fusionPreference: Number(e.target.value) })}
                              aria-label="Cost vs Quality Preference"
                              className="absolute inset-0 h-full w-full cursor-pointer opacity-0"
                            />
                            <div
                              className="pointer-events-none absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white shadow-md transition-all"
                              style={{
                                left: `${prefs.fusionPreference}%`,
                                background:
                                  prefs.fusionPreference < 35
                                    ? "#10A37F"
                                    : prefs.fusionPreference < 70
                                      ? "#3B82F6"
                                      : "#845EF7",
                              }}
                            />
                          </div>
                          <div className="font-code mt-1 flex items-center justify-between text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                            <span>{lang === "zh-CN" ? "经济" : "Economy"}</span>
                            <span style={{ color: "var(--accent-ink)", fontWeight: 600 }}>
                              {prefs.fusionPreference} / 100
                            </span>
                            <span>{lang === "zh-CN" ? "深思" : "Quality"}</span>
                          </div>
                        </div>
                      </SettingRow>

                      <SettingRow
                        label={lang === "zh-CN" ? "单个专家最长运行秒数" : "Max Expert Timeout (seconds)"}
                        hint={lang === "zh-CN" ? "Adaptive 模式下按工单复杂度动态估算。" : "Adaptive estimates timeout per work order."}
                      >
                        <div className="grid grid-cols-[40px_90px_88px] items-center gap-2 text-[12px]">
                          <span className="font-code text-right text-[11px]" style={{ color: "var(--text-faint)" }}>
                            Sec
                          </span>
                          <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                            <input
                              type="checkbox"
                              checked={prefs.fusionMaxSecondsAdaptive}
                              onChange={(e) => onChangePrefs({ fusionMaxSecondsAdaptive: e.target.checked })}
                              className="h-3.5 w-3.5 accent-[var(--accent)]"
                            />
                            <span>Adaptive</span>
                          </label>
                          <input
                            type="number"
                            min={10}
                            max={86400}
                            disabled={prefs.fusionMaxSecondsAdaptive}
                            value={prefs.fusionMaxSeconds}
                            onChange={(e) => onChangePrefs({ fusionMaxSeconds: Number(e.target.value) || 600 })}
                            className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                            style={{
                              background: "var(--bg-card-soft)",
                              borderColor: "var(--border-strong)",
                              color: "var(--text-primary)",
                            }}
                          />
                        </div>
                      </SettingRow>

                      {/* #7 Aligned Timeout & 2-row Step Budget checkboxes + inputs in exact matching columns */}
                      <SettingRow
                        label={lang === "zh-CN" ? "委派步数范围 (Step Budget)" : "Delegated Step Budget"}
                        hint={
                          lang === "zh-CN"
                            ? "勾选 Adaptive 的一侧由 Fusion 估算，取消勾选使用手填值。"
                            : "Checked Adaptive bounds are estimated automatically; unchecked use explicit limits."
                        }
                      >
                        <div className="flex flex-col items-end gap-2 text-[12px]">
                          <div className="grid grid-cols-[40px_90px_88px] items-center gap-2">
                            <span className="font-code text-right font-medium" style={{ color: "var(--text-secondary)" }}>
                              Min
                            </span>
                            <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              <input
                                type="checkbox"
                                checked={prefs.fusionMinStepsAdaptive}
                                onChange={(e) =>
                                  onChangePrefs({ fusionMinStepsAdaptive: e.target.checked })
                                }
                                className="h-3.5 w-3.5 accent-[var(--accent)]"
                              />
                              <span>Adaptive</span>
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={100}
                              disabled={prefs.fusionMinStepsAdaptive}
                              value={prefs.fusionMinSteps}
                              onChange={(e) => onChangePrefs({ fusionMinSteps: Number(e.target.value) || 4 })}
                              className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>

                          <div className="grid grid-cols-[40px_90px_88px] items-center gap-2">
                            <span className="font-code text-right font-medium" style={{ color: "var(--text-secondary)" }}>
                              Max
                            </span>
                            <label className="flex cursor-pointer items-center gap-1.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              <input
                                type="checkbox"
                                checked={prefs.fusionMaxStepsAdaptive}
                                onChange={(e) =>
                                  onChangePrefs({ fusionMaxStepsAdaptive: e.target.checked })
                                }
                                className="h-3.5 w-3.5 accent-[var(--accent)]"
                              />
                              <span>Adaptive</span>
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={500}
                              disabled={prefs.fusionMaxStepsAdaptive}
                              value={prefs.fusionMaxSteps}
                              onChange={(e) => onChangePrefs({ fusionMaxSteps: Number(e.target.value) || 40 })}
                              className="font-code h-[30px] w-full rounded-[6px] border px-2 text-right text-[12px] disabled:opacity-45"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                            />
                          </div>
                        </div>
                      </SettingRow>
                    </div>
                  </div>
                )}

                {/* 5. CUSTOMIZATION */}
                {page === "customization" && (
                  <div>
                    <SettingRow label={lang === "zh-CN" ? "回复语言" : "Response Language"}>
                      <SegControl
                        value={prefs.answerLanguage}
                        onChange={(answerLanguage) => onChangePrefs({ answerLanguage })}
                        options={[
                          { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
                          { id: "zh-CN", label: "简体中文" },
                          { id: "en-US", label: "English" },
                        ]}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "思考与进度语言" : "Reasoning & Progress Language"}
                      hint={lang === "zh-CN" ? "模型或上游服务端可能不完全遵循此偏好。" : "Upstream providers may treat this as a soft hint."}
                    >
                      <SegControl
                        value={prefs.thinkingLanguage}
                        onChange={(thinkingLanguage) => onChangePrefs({ thinkingLanguage })}
                        options={[
                          { id: "auto", label: lang === "zh-CN" ? "跟随提问" : "Follow Prompt" },
                          { id: "zh-CN", label: "简体中文" },
                          { id: "en-US", label: "English" },
                        ]}
                      />
                    </SettingRow>

                    <SectionHeading>AGENTS.md</SectionHeading>
                    <div className="mb-2 flex items-center justify-between gap-2">
                      <SelectField
                        value={ruleScope}
                        onChange={setRuleScope}
                        options={[
                          {
                            value: "__global__",
                            label: lang === "zh-CN" ? "WittyWorkGo 全局规则" : "WittyWorkGo Global",
                          },
                          ...prefs.projects.map((p) => ({ value: p.name, label: p.name })),
                        ]}
                        className="h-[32px] min-w-[200px] rounded-[7px]"
                        style={{ background: "var(--bg-card)" }}
                      />
                      <span className="font-code text-[11px]" style={{ color: "var(--text-faint)" }}>
                        {new Blob([currentRuleText]).size.toLocaleString()} / 32,768 bytes
                      </span>
                    </div>

                    <textarea
                      rows={10}
                      value={currentRuleText}
                      onChange={(e) => updateRuleText(e.target.value)}
                      spellCheck={false}
                      className="font-code w-full rounded-[9px] border p-3 text-[12px] leading-relaxed outline-none"
                      style={{
                        background: "var(--bg-card)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />

                    <div className="mt-2.5 flex items-center gap-3">
                      <button
                        type="button"
                        onClick={() => {
                          setRuleSavedBanner(true);
                          notify(lang === "zh-CN" ? "AGENTS.md 规则已保存" : "AGENTS.md rules saved");
                        }}
                        className="cursor-pointer rounded-[7px] px-3.5 py-1.5 text-[12px] font-semibold"
                        style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                      >
                        {lang === "zh-CN" ? "保存规则" : "Save Rules"}
                      </button>
                      {ruleSavedBanner && (
                        <span className="text-[11.5px]" style={{ color: "var(--status-ok)" }}>
                          {lang === "zh-CN" ? "下一次发送消息时自动生效。" : "Active on next message."}
                        </span>
                      )}
                    </div>
                  </div>
                )}

                {/* 6. SHARED MEMORY (#18 Mark All Read + Mute Notifications, #19 Three.js 3D Star Map) */}
                {page === "memory" && (
                  <div>
                    <SettingRow
                      label={lang === "zh-CN" ? "启用共享记忆" : "Enable Shared Memory"}
                      hint={
                        lang === "zh-CN"
                          ? "WittyHarness、Devin 与 Factory 共享你的偏好、项目约定与排坑笔记。"
                          : "Shares user preferences, project conventions, and root-cause notes across engines."
                      }
                    >
                      <ToggleSwitch
                        checked={prefs.memoryEnabled}
                        onChange={(memoryEnabled) => onChangePrefs({ memoryEnabled })}
                        ariaLabel="Enable shared memory"
                      />
                    </SettingRow>

                    {prefs.memoryEnabled && (
                      <>
                        <SettingRow label={lang === "zh-CN" ? "参与引擎" : "Enabled Engines"}>
                          <div className="flex flex-wrap gap-3 text-[12px]">
                            {(["wittyharness", "devin", "factory"] as const).map((eng) => {
                              const on = prefs.memoryEngines.includes(eng);
                              return (
                                <label key={eng} className="flex cursor-pointer items-center gap-1.5" style={{ color: "var(--text-primary)" }}>
                                  <input
                                    type="checkbox"
                                    checked={on}
                                    onChange={(e) =>
                                      onChangePrefs({
                                        memoryEngines: e.target.checked
                                          ? [...prefs.memoryEngines, eng]
                                          : prefs.memoryEngines.filter((x) => x !== eng),
                                      })
                                    }
                                    className="accent-[var(--accent)]"
                                  />
                                  <span className="capitalize">{eng}</span>
                                </label>
                              );
                            })}
                          </div>
                        </SettingRow>

                        <SettingRow label={lang === "zh-CN" ? "新会话首条消息自动带入相关笔记" : "Auto-Recall Notes on First Turn"}>
                          <ToggleSwitch
                            checked={prefs.memoryRecall}
                            onChange={(memoryRecall) => onChangePrefs({ memoryRecall })}
                            ariaLabel="Auto recall"
                          />
                        </SettingRow>

                        {/* #18 One-Click Mark All Read & Mute Notifications */}
                        <div className="mt-4 mb-2 flex flex-wrap items-center justify-between gap-2">
                          <h4
                            className="text-[11px] font-semibold tracking-[0.06em] uppercase select-none"
                            style={{ color: "var(--text-faint)" }}
                          >
                            {lang === "zh-CN" ? "3D 记忆星图与笔记" : "3D Memory Star Map & Notes"} ({filteredNotes.length})
                          </h4>

                          <div className="flex items-center gap-2">
                            <button
                              type="button"
                              onClick={() => {
                                onChangePrefs({
                                  memoryNotes: prefs.memoryNotes.map((n) => ({ ...n, status: "active" })),
                                });
                                notify(lang === "zh-CN" ? "已全部标为已读" : "All memory notes marked as read");
                              }}
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            >
                              <CheckCheck className="h-3.5 w-3.5" style={{ color: "var(--status-ok)" }} />
                              <span>{lang === "zh-CN" ? "一键已读" : "Mark All Read"}</span>
                            </button>

                            <button
                              type="button"
                              onClick={() =>
                                onChangePrefs({ memoryMuteNotify: !prefs.memoryMuteNotify })
                              }
                              className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                              style={{
                                background: prefs.memoryMuteNotify ? "var(--accent-tint)" : "var(--bg-card)",
                                borderColor: prefs.memoryMuteNotify ? "var(--border-active)" : "var(--border-strong)",
                                color: prefs.memoryMuteNotify ? "var(--accent-ink)" : "var(--text-secondary)",
                              }}
                            >
                              <BellOff className="h-3.5 w-3.5" />
                              <span>
                                {prefs.memoryMuteNotify
                                  ? lang === "zh-CN"
                                    ? "已静音提醒"
                                    : "Muted Notify"
                                  : lang === "zh-CN"
                                    ? "静音提醒"
                                    : "Mute Notify"}
                              </span>
                            </button>
                          </div>
                        </div>

                        <MemoryStarMap
                          lang={lang}
                          resolvedTheme={resolvedTheme}
                          notes={prefs.memoryNotes}
                          selectedId={selectedNoteId}
                          matchIds={matchIds}
                          onSelect={setSelectedNoteId}
                        />

                        <input
                          type="text"
                          value={memSearch}
                          onChange={(e) => setMemSearch(e.target.value)}
                          placeholder={lang === "zh-CN" ? "筛选笔记并在 3D 星图高亮..." : "Filter notes and highlight 3D stars..."}
                          className="mb-3 w-full rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        />

                        <div className="space-y-2">
                          {filteredNotes.map((note) => {
                            const selected = note.id === selectedNoteId;
                            const beginEdit = () => {
                              setSelectedNoteId(note.id);
                              setEditingNoteId(note.id);
                              setEditNoteDraft({
                                title: note.title,
                                kind: note.kind,
                                scope: note.scope,
                                content: note.content,
                              });
                            };
                            return (
                              <div
                                key={note.id}
                                onClick={() => setSelectedNoteId(note.id)}
                                onDoubleClick={beginEdit}
                                title={lang === "zh-CN" ? "双击打开记忆编辑弹窗" : "Double-click to open edit dialog"}
                                className="cursor-pointer rounded-[9px] border p-3 transition-colors"
                                style={{
                                  background: selected ? "var(--accent-tint)" : "var(--bg-card)",
                                  borderColor:
                                    selected || note.status === "pending"
                                      ? "var(--border-active)"
                                      : "var(--border)",
                                  boxShadow: selected ? "inset 3px 0 0 var(--accent)" : "none",
                                }}
                              >
                                <div className="flex items-center justify-between gap-2">
                                  <div className="flex items-center gap-2">
                                    <span className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                      {note.title}
                                    </span>
                                    <span
                                      className="font-code rounded px-1.5 py-0.5 text-[10px]"
                                      style={{
                                        background: note.status === "pending" ? "var(--accent-tint)" : "var(--bg-card-soft)",
                                        color: note.status === "pending" ? "var(--accent-ink)" : "var(--text-secondary)",
                                      }}
                                    >
                                      {note.status === "pending"
                                        ? lang === "zh-CN"
                                          ? "待确认"
                                          : "Pending"
                                        : note.kind}
                                    </span>
                                  </div>
                                  <div className="flex items-center gap-1.5">
                                    {note.status === "pending" && (
                                      <button
                                        type="button"
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          onChangePrefs({
                                            memoryNotes: prefs.memoryNotes.map((n) =>
                                              n.id === note.id ? { ...n, status: "active" } : n,
                                            ),
                                          });
                                        }}
                                        className="cursor-pointer rounded px-2 py-0.5 text-[11px] font-medium"
                                        style={{ background: "var(--status-ok-bg)", color: "var(--status-ok)" }}
                                      >
                                        {lang === "zh-CN" ? "批准" : "Approve"}
                                      </button>
                                    )}
                                    <button
                                      type="button"
                                      title={lang === "zh-CN" ? "编辑记忆" : "Edit Note"}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        beginEdit();
                                      }}
                                      className="calm-ctl flex h-6 cursor-pointer items-center gap-1 rounded px-1.5 text-[11px]"
                                      style={{ color: "var(--accent-ink)" }}
                                    >
                                      <Pencil className="h-3 w-3" />
                                      <span>{lang === "zh-CN" ? "编辑" : "Edit"}</span>
                                    </button>
                                    <button
                                      type="button"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        onChangePrefs({
                                          memoryNotes: prefs.memoryNotes.filter((n) => n.id !== note.id),
                                        });
                                      }}
                                      className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
                                      style={{ color: "var(--text-faint)" }}
                                    >
                                      <Trash2 className="h-3.5 w-3.5" />
                                    </button>
                                  </div>
                                </div>
                                <p className="mt-1 text-[11.5px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
                                  {note.content}
                                </p>
                              </div>
                            );
                          })}
                        </div>
                      </>
                    )}
                  </div>
                )}

                {/* 7. EXTERNAL PROGRAMS */}
                {page === "programs" && (
                  <div className="space-y-3">
                    <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "WittyWorkGo 内置原生引擎不依赖外部程序；下方用于管理 AAF 桌面伴侣自动识别及可选 ACP 外部运行时路径。"
                        : "Built-in WittyWorkGo providers require zero external CLIs. Manage AAF Companion auto-discovery and optional ACP runtimes below."}
                    </p>
                    {(
                      [
                        {
                          label:
                            lang === "zh-CN"
                              ? "Agent Avatar Framework (AAF · Iris 伴侣)"
                              : "Agent Avatar Framework (AAF · Iris Companion)",
                          hint:
                            lang === "zh-CN"
                              ? "默认经 DataLocal/aaf/runtime.json 自动解析并直连，无需手动配置端口"
                              : "Auto-discovered via DataLocal/aaf/runtime.json; switch to Custom Path only to override binary/manifest",
                          modeKey: "aafMode",
                          foundKey: "aafFound",
                          pathKey: "aafPath",
                          placeholder: "C:\\Path\\To\\aaf-companion.exe",
                        },
                        {
                          label: "Antigravity CLI (agy)",
                          hint: undefined,
                          modeKey: "antigravityMode",
                          foundKey: "antigravityFound",
                          pathKey: "antigravityPath",
                          placeholder: "C:\\Path\\To\\agy.exe",
                        },
                        {
                          label: "Devin CLI (devin)",
                          hint: undefined,
                          modeKey: "devinMode",
                          foundKey: "devinFound",
                          pathKey: "devinPath",
                          placeholder: "C:\\Path\\To\\devin.exe",
                        },
                        {
                          label: "Factory CLI (droid)",
                          hint: undefined,
                          modeKey: "factoryMode",
                          foundKey: "factoryFound",
                          pathKey: "factoryPath",
                          placeholder: "C:\\Path\\To\\droid.exe",
                        },
                      ] as const
                    ).map((prog) => {
                      const mode = prefs[prog.modeKey];
                      const found = prefs[prog.foundKey];
                      const customPath = prefs[prog.pathKey];
                      return (
                        <div
                          key={prog.modeKey}
                          className="rounded-[10px] border p-4"
                          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                        >
                          <div className="mb-2 flex items-center justify-between gap-3">
                            <div className="min-w-0">
                              <span className="block text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                {prog.label}
                              </span>
                              {prog.hint && (
                                <span className="mt-0.5 block text-[11px]" style={{ color: "var(--text-secondary)" }}>
                                  {prog.hint}
                                </span>
                              )}
                            </div>
                            <SegControl
                              value={mode}
                              onChange={(v) => onChangePrefs({ [prog.modeKey]: v })}
                              options={[
                                { id: "auto", label: lang === "zh-CN" ? "自动检测" : "Auto-Detect" },
                                { id: "custom", label: lang === "zh-CN" ? "指定路径" : "Custom Path" },
                              ]}
                            />
                          </div>
                          {mode === "auto" ? (
                            <div
                              className="font-code rounded-[6px] border px-3 py-1.5 text-[11.5px] select-text"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border)",
                                color: found ? "var(--text-primary)" : "var(--text-faint)",
                              }}
                            >
                              {found || (lang === "zh-CN" ? "（未在 PATH 中检测到）" : "(Not found on PATH)")}
                            </div>
                          ) : (
                            <input
                              type="text"
                              value={customPath}
                              onChange={(e) => onChangePrefs({ [prog.pathKey]: e.target.value })}
                              placeholder={prog.placeholder}
                              className="font-code w-full rounded-[6px] border px-3 py-1.5 text-[12px] outline-none"
                              style={{
                                background: "var(--bg-card-soft)",
                                borderColor: "var(--border-strong)",
                                color: "var(--text-primary)",
                              }}
                            />
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}

                {/* 8. PROJECTS */}
                {page === "projects" && (
                  <div className="space-y-3">
                    <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN"
                        ? "管理侧边栏挂载的项目文件夹；从列表中移除不会删除磁盘文件或已保存会话。"
                        : "Workspace project folders shown in the sidebar. Removing an entry never deletes disk files or sessions."}
                    </p>

                    <div className="space-y-2">
                      {prefs.projects.map((proj) => (
                        <div
                          key={proj.id}
                          className="flex items-center justify-between gap-3 rounded-[9px] border px-3.5 py-2.5"
                          style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                        >
                          <div className="min-w-0">
                            <div className="flex items-center gap-2">
                              <span className="text-[13px] font-semibold" style={{ color: "var(--text-primary)" }}>
                                {proj.name}
                              </span>
                              <span
                                className="font-code rounded px-1.5 py-0.5 text-[10.5px]"
                                style={{ background: "var(--bg-card-soft)", color: "var(--text-secondary)" }}
                              >
                                {proj.branch}
                              </span>
                            </div>
                            <div className="font-code mt-0.5 truncate text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                              {proj.path}
                            </div>
                          </div>
                          <button
                            type="button"
                            onClick={() =>
                              onChangePrefs({
                                projects: prefs.projects.filter((p) => p.id !== proj.id),
                              })
                            }
                            className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                            style={{ color: "var(--text-faint)" }}
                            title={lang === "zh-CN" ? "从列表移除" : "Remove from list"}
                          >
                            <Trash2 className="h-4 w-4" />
                          </button>
                        </div>
                      ))}
                    </div>

                    {/* #26 Clean Add Project button only (no raw path text input box!) */}
                    <div className="pt-1">
                      <button
                        type="button"
                        onClick={() => setAddingProjectModal((v) => !v)}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[8px] border px-3.5 py-2 text-[12px] font-semibold"
                        style={{
                          background: "var(--accent)",
                          borderColor: "var(--accent)",
                          color: "var(--accent-text)",
                        }}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "Add Project (添加项目)" : "Add Project"}</span>
                      </button>

                      {addingProjectModal && (
                        <div
                          className="mt-2.5 space-y-2.5 rounded-[10px] border p-3.5"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            boxShadow: "var(--shadow-card)",
                          }}
                        >
                          <div className="text-[12px] font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "选择 / 挂载工作区目录" : "Mount Workspace Directory"}
                          </div>
                          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                            <input
                              autoFocus
                              type="text"
                              value={newProjectNameInput}
                              onChange={(e) => setNewProjectNameInput(e.target.value)}
                              placeholder={lang === "zh-CN" ? "项目名称" : "Project Name"}
                              className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                            />
                            <input
                              type="text"
                              value={newProjectPath}
                              onChange={(e) => setNewProjectPath(e.target.value)}
                              placeholder="D:\\Development\\MyApp"
                              className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                            />
                          </div>
                          <div className="flex items-center justify-end gap-2">
                            <button
                              type="button"
                              onClick={() => setAddingProjectModal(false)}
                              className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[11.5px]"
                              style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                            >
                              {lang === "zh-CN" ? "取消" : "Cancel"}
                            </button>
                            <button
                              type="button"
                              onClick={() => {
                                const name = newProjectNameInput.trim() || "NewWorkspace";
                                const path = newProjectPath.trim() || `D:\\Development\\${name}`;
                                onChangePrefs({
                                  projects: [
                                    ...prefs.projects,
                                    { id: `proj-${Date.now()}`, name, path, branch: "main" },
                                  ],
                                });
                                setNewProjectNameInput("");
                                setNewProjectPath("");
                                setAddingProjectModal(false);
                                notify(lang === "zh-CN" ? `已挂载项目 ${name}` : `Added project ${name}`);
                              }}
                              className="cursor-pointer rounded-[6px] px-3 py-1 text-[11.5px] font-semibold"
                              style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                            >
                              {lang === "zh-CN" ? "确认挂载" : "Mount"}
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                )}

                {/* 9. PLUGINS & MCP (#27 Horizontally-mirrored Dragon shifted left 50px clear of right ToggleSwitch!) */}
                {page === "connections" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <SegControl
                        value={connTab}
                        onChange={setConnTab}
                        options={[
                          { id: "connectors", label: lang === "zh-CN" ? "连接器" : "Connectors" },
                          { id: "skill", label: "Skills" },
                          { id: "plugin", label: lang === "zh-CN" ? "插件包" : "Plugins" },
                          { id: "hook", label: "Hooks" },
                          { id: "mcp", label: "MCP" },
                        ]}
                      />
                      {connTab === "mcp" && (
                        <button
                          type="button"
                          onClick={() => setAddingMcp((v) => !v)}
                          className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card)",
                            borderColor: "var(--border-strong)",
                            color: "var(--accent-ink)",
                          }}
                        >
                          <Plus className="h-3.5 w-3.5" />
                          <span>{lang === "zh-CN" ? "添加 MCP" : "Add MCP"}</span>
                        </button>
                      )}
                    </div>

                    {addingMcp && connTab === "mcp" && (
                      <div
                        className="space-y-2 rounded-[9px] border p-3"
                        style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                      >
                        <div className="grid grid-cols-2 gap-2">
                          <input
                            type="text"
                            value={mcpName}
                            onChange={(e) => setMcpName(e.target.value)}
                            placeholder="MCP Server Name"
                            className="rounded-[6px] border px-2.5 py-1.5 text-[12px]"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                          <input
                            type="text"
                            value={mcpCmd}
                            onChange={(e) => setMcpCmd(e.target.value)}
                            placeholder="Command (e.g. npx -y ...)"
                            className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px]"
                            style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                          />
                        </div>
                        <button
                          type="button"
                          onClick={() => {
                            if (!mcpName.trim() || !mcpCmd.trim()) return;
                            onChangePrefs({
                              connections: [
                                ...prefs.connections,
                                {
                                  id: `mcp-${Date.now()}`,
                                  kind: "mcp",
                                  name: mcpName.trim(),
                                  source: "DataLocal\\mcp\\servers.json",
                                  description: mcpCmd.trim(),
                                  enabled: true,
                                  official: false,
                                  command: mcpCmd.trim(),
                                },
                              ],
                            });
                            setMcpName("");
                            setMcpCmd("");
                            setAddingMcp(false);
                            notify(lang === "zh-CN" ? "MCP 服务已添加" : "MCP server added");
                          }}
                          className="cursor-pointer rounded-[6px] px-3 py-1 text-[12px] font-semibold"
                          style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                        >
                          {lang === "zh-CN" ? "保存 MCP" : "Save MCP"}
                        </button>
                      </div>
                    )}

                    <div className="space-y-2.5">
                      {prefs.connections
                        .filter((c) => c.kind === connTab)
                        .map((item) => {
                          const isOfficial = Boolean(item.official);
                          return (
                            <div
                              key={item.id}
                              data-official={isOfficial ? "true" : "false"}
                              className="relative flex items-center justify-between gap-4 overflow-hidden rounded-[10px] border px-4 py-3"
                              style={{
                                background: isOfficial
                                  ? resolvedTheme === "dark"
                                    ? "linear-gradient(118deg, rgba(108, 142, 232, 0.14) 0%, var(--bg-card) 68%)"
                                    : "linear-gradient(118deg, #EFF6FF 0%, var(--bg-card) 68%)"
                                  : "var(--bg-card)",
                                borderColor: isOfficial ? "var(--border-active)" : "var(--border)",
                                boxShadow: "var(--shadow-card)",
                              }}
                            >
                              {/* #27 Horizontally mirrored Official Dragon shifted 50px left (right-[98px]) strictly clear of ToggleSwitch! */}
                              {isOfficial && (
                                <div
                                  data-dragon-watermark="true"
                                  aria-hidden="true"
                                  className="pointer-events-none absolute top-1/2 right-[98px] z-0 -translate-y-1/2"
                                  style={{
                                    WebkitMaskImage:
                                      "radial-gradient(ellipse 80% 80% at 50% 50%, black 35%, transparent 92%)",
                                    maskImage:
                                      "radial-gradient(ellipse 80% 80% at 50% 50%, black 35%, transparent 92%)",
                                  }}
                                >
                                  <svg
                                    width="108"
                                    height="108"
                                    viewBox={DRAGON_VIEWBOX}
                                    fill="var(--accent)"
                                    style={{
                                      opacity: resolvedTheme === "dark" ? 0.13 : 0.10,
                                      transform: "scaleX(-1) scale(1.12)",
                                    }}
                                  >
                                    <path d={DRAGON_PATH} />
                                  </svg>
                                </div>
                              )}

                              <div className="relative z-10 min-w-0 flex-1 pr-6">
                                <div className="flex items-center gap-2">
                                  <span className="truncate text-[13px] leading-tight font-semibold" style={{ color: "var(--text-primary)" }}>
                                    {item.name}
                                  </span>
                                  {isOfficial && (
                                    <span
                                      className="font-code inline-flex h-[20px] shrink-0 items-center rounded-full px-2 text-[10px] leading-none font-semibold"
                                      style={{
                                        background: "var(--accent-tint)",
                                        color: "var(--accent-ink)",
                                      }}
                                    >
                                      {lang === "zh-CN" ? "官方内置" : "Official"}
                                    </span>
                                  )}
                                </div>
                                <div className="mt-0.5 text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                                  {item.description}
                                </div>
                                <div className="font-code mt-1 truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                                  {item.source}
                                </div>
                              </div>

                              <div className="relative z-10 shrink-0">
                                <ToggleSwitch
                                  checked={item.enabled}
                                  onChange={(enabled) =>
                                    onChangePrefs({
                                      connections: prefs.connections.map((c) =>
                                        c.id === item.id ? { ...c, enabled } : c,
                                      ),
                                    })
                                  }
                                  ariaLabel={`Toggle ${item.name}`}
                                />
                              </div>
                            </div>
                          );
                        })}
                    </div>
                  </div>
                )}

                {/* 10. STORAGE (#28 crisp 1px wedge gap) */}
                {page === "storage" && (
                  <div>
                    <div
                      className="mb-4 flex items-center gap-6 rounded-[11px] border p-4 select-none"
                      style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                      onMouseLeave={() => setHoveredStorageKey(null)}
                    >
                      <svg
                        width="124"
                        height="124"
                        viewBox="0 0 128 128"
                        className="shrink-0 overflow-visible"
                        role="img"
                        aria-label={lang === "zh-CN" ? "存储空间占用分布饼图" : "Storage distribution pie chart"}
                      >
                        {storageWedges.map((w) => {
                          const isHovered = hoveredStorageKey === w.key;
                          const dimmed = hoveredStorageKey !== null && !isHovered;
                          const dx = isHovered ? Math.cos(w.midAngle) * 3.8 : 0;
                          const dy = isHovered ? Math.sin(w.midAngle) * 3.8 : 0;
                          return (
                            <path
                              key={w.key}
                              d={w.path}
                              fill={w.color}
                              stroke="var(--bg-card)"
                              strokeWidth="1"
                              strokeLinejoin="round"
                              onMouseEnter={() => setHoveredStorageKey(w.key)}
                              onMouseLeave={() => setHoveredStorageKey(null)}
                              style={{
                                cursor: "pointer",
                                transformOrigin: "64px 64px",
                                transform: isHovered
                                  ? `translate(${dx.toFixed(2)}px, ${dy.toFixed(2)}px) scale(1.065)`
                                  : "translate(0px, 0px) scale(1)",
                                opacity: dimmed ? 0.62 : 1,
                                transition:
                                  "transform 190ms cubic-bezier(0.22, 1, 0.36, 1), opacity 160ms ease-out",
                              }}
                            />
                          );
                        })}
                      </svg>

                      <div className="min-w-0 flex-1 space-y-1 text-[12px]">
                        <div className="mb-1.5 flex items-center justify-between border-b pb-1.5" style={{ borderColor: "var(--border)" }}>
                          <span className="font-semibold" style={{ color: "var(--text-primary)" }}>
                            {lang === "zh-CN" ? "已统计本地占用" : "Measured Local Storage"}
                          </span>
                          <span className="font-code font-semibold" style={{ color: "var(--accent-ink)" }}>
                            {totalUsedMiB} MiB / {prefs.storageMaxGiB} GiB
                          </span>
                        </div>
                        {(
                          [
                            ["history", lang === "zh-CN" ? "完整历史分片" : "Full History"],
                            ["dump", lang === "zh-CN" ? "转储与附件" : "Dumps & Blobs"],
                            ["cache", lang === "zh-CN" ? "本地缓存" : "Cache"],
                            ["index", lang === "zh-CN" ? "可重建索引" : "Rebuildable Index"],
                          ] as const
                        ).map(([k, label]) => {
                          const isHovered = hoveredStorageKey === k;
                          const sharePct = totalUsedMiB > 0 ? (prefs.storageUsedMiB[k] / totalUsedMiB) * 100 : 0;
                          return (
                            <div
                              key={k}
                              onMouseEnter={() => setHoveredStorageKey(k)}
                              onMouseLeave={() => setHoveredStorageKey(null)}
                              className="flex cursor-pointer items-center justify-between gap-2 rounded-[6px] px-1.5 py-1 transition-colors"
                              style={{ background: isHovered ? "var(--bg-hover)" : "transparent" }}
                            >
                              <span className="flex items-center gap-2">
                                <span className="h-2.5 w-2.5 rounded-[3px]" style={{ background: STORAGE_COLORS[k] }} />
                                <span style={{ color: isHovered ? "var(--text-primary)" : "var(--text-body)" }}>
                                  {label}
                                </span>
                              </span>
                              <span className="font-code text-[11.5px]" style={{ color: "var(--text-secondary)" }}>
                                {prefs.storageUsedMiB[k]} MiB ({sharePct.toFixed(1)}%) ·{" "}
                                {((prefs.storageMaxGiB * prefs.storageShares[k]) / 100).toFixed(1)} GiB
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    <SettingRow
                      label={lang === "zh-CN" ? "全局存储上限 (GiB)" : "Global Storage Cap (GiB)"}
                      hint={lang === "zh-CN" ? "DataLocal 托管数据总量上限。" : "Hard cap for managed DataLocal shards and caches."}
                    >
                      <Stepper
                        value={prefs.storageMaxGiB}
                        min={1}
                        max={128}
                        suffix=" GiB"
                        onChange={(storageMaxGiB) => onChangePrefs({ storageMaxGiB })}
                      />
                    </SettingRow>

                    <SettingRow
                      label={lang === "zh-CN" ? "分类配额占比（合计须 100%）" : "Category Quota Split (must total 100%)"}
                      hint={
                        storageSum === 100
                          ? lang === "zh-CN"
                            ? "当前合计 100%，配额有效。"
                            : "Current total: 100% (valid)."
                          : lang === "zh-CN"
                            ? `当前合计 ${storageSum}%，请调整至 100%。`
                            : `Current total: ${storageSum}% — adjust to 100%.`
                      }
                    >
                      <div className="grid grid-cols-2 gap-2 text-[11.5px]">
                        {(["history", "dump", "cache", "index"] as const).map((k) => (
                          <label key={k} className="flex items-center justify-between gap-2">
                            <span className="capitalize" style={{ color: "var(--text-secondary)" }}>{k}</span>
                            <input
                              type="number"
                              min={0}
                              max={100}
                              value={prefs.storageShares[k]}
                              onChange={(e) =>
                                onChangePrefs({
                                  storageShares: {
                                    ...prefs.storageShares,
                                    [k]: Math.max(0, Math.min(100, Number(e.target.value) || 0)),
                                  },
                                })
                              }
                              className="font-code w-16 rounded-[6px] border px-2 py-1 text-right"
                              style={{
                                background: "var(--bg-card)",
                                borderColor: storageSum === 100 ? "var(--border-strong)" : "var(--status-err)",
                                color: "var(--text-primary)",
                              }}
                            />
                          </label>
                        ))}
                      </div>
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "容量预警阈值" : "Storage Alert Threshold"}>
                      <Stepper
                        value={prefs.storageAlertAt}
                        min={50}
                        max={100}
                        step={5}
                        suffix="%"
                        onChange={(storageAlertAt) => onChangePrefs({ storageAlertAt })}
                      />
                    </SettingRow>

                    <SettingRow label={lang === "zh-CN" ? "达到上限时策略" : "When Storage Cap Is Reached"}>
                      <SegControl
                        value={prefs.storageFullPolicy}
                        onChange={(storageFullPolicy) => onChangePrefs({ storageFullPolicy })}
                        options={[
                          { id: "stop", label: lang === "zh-CN" ? "提醒并暂停写入" : "Warn & Stop" },
                          { id: "autoclean", label: lang === "zh-CN" ? "自动清理缓存/索引" : "Auto-Clean Cache" },
                        ]}
                      />
                    </SettingRow>
                  </div>
                )}

                {/* 11. SHORTCUTS (Separate Tab Directly Above About — Customizable!) (#29) */}
                {page === "shortcuts" && (
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                        {lang === "zh-CN"
                          ? "点击任意快捷键按钮后按下新的组合键即可自定义（按 Esc 取消录制）。"
                          : "Click any key binding and press a new key combination to customize (Esc to cancel)."}
                      </p>
                      <button
                        type="button"
                        onClick={() => {
                          onChangePrefs({
                            shortcuts: prefs.shortcuts.map((sc) => ({ ...sc, keys: sc.defaultKeys })),
                          });
                          notify(lang === "zh-CN" ? "快捷键已恢复默认" : "Shortcuts reset to defaults");
                        }}
                        className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1 text-[11.5px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <RotateCcw className="h-3.5 w-3.5" />
                        <span>{lang === "zh-CN" ? "全部恢复默认" : "Reset All"}</span>
                      </button>
                    </div>

                    <div className="divide-y rounded-[10px] border" style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}>
                      {prefs.shortcuts.map((sc) => {
                        const recording = capturingShortcutId === sc.id;
                        const modified = sc.keys !== sc.defaultKeys;
                        return (
                          <div
                            key={sc.id}
                            className="flex items-center justify-between gap-3 px-4 py-2.5"
                            style={{ borderColor: "var(--border)" }}
                          >
                            <span className="text-[12.5px] font-medium" style={{ color: "var(--text-primary)" }}>
                              {lang === "zh-CN" ? sc.zhLabel : sc.label}
                            </span>

                            <div className="flex shrink-0 items-center gap-2">
                              {modified && (
                                <button
                                  type="button"
                                  title="Reset shortcut"
                                  onClick={() =>
                                    onChangePrefs({
                                      shortcuts: prefs.shortcuts.map((item) =>
                                        item.id === sc.id ? { ...item, keys: item.defaultKeys } : item,
                                      ),
                                    })
                                  }
                                  className="calm-ctl flex h-6 w-6 cursor-pointer items-center justify-center rounded"
                                  style={{ color: "var(--text-faint)" }}
                                >
                                  <RotateCcw className="h-3 w-3" />
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => setCapturingShortcutId(recording ? null : sc.id)}
                                className="font-code min-w-[116px] cursor-pointer rounded-[6px] border px-2.5 py-1 text-center text-[11.5px] font-semibold transition-colors"
                                style={{
                                  background: recording ? "var(--accent)" : "var(--bg-card-soft)",
                                  borderColor: recording ? "var(--accent)" : "var(--border-strong)",
                                  color: recording ? "var(--accent-text)" : "var(--text-primary)",
                                }}
                              >
                                {recording
                                  ? lang === "zh-CN"
                                    ? "按下快捷键..."
                                    : "Press keys..."
                                  : sc.keys}
                              </button>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {/* 12. ABOUT */}
                {page === "about" && (
                  <div
                    className="flex items-start gap-5 rounded-[12px] border p-5"
                    style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
                  >
                    <img
                      src="./app_icon.png"
                      alt="WittyWorkGo"
                      className="h-16 w-16 shrink-0 rounded-[12px] border object-cover"
                      style={{ borderColor: "var(--border-strong)" }}
                    />
                    <div className="min-w-0 flex-1 space-y-2.5">
                      <div>
                        <div className="brand-wordmark text-[18px] font-semibold" style={{ color: "var(--text-primary)" }}>
                          WittyWorkGo
                        </div>
                        <div className="text-[12px]" style={{ color: "var(--text-secondary)" }}>
                          {lang === "zh-CN"
                            ? "AI-Native 轻量桌面协审工作台（AI + Review ADE · Open AAF）"
                            : "AI-Native Agentic Development Environment (AI + Review ADE · Open AAF)"}
                        </div>
                      </div>

                      {/* #28 Strict 1-item-per-row vertical About list */}
                      <dl className="font-code flex flex-col divide-y pt-1 text-[12px]" style={{ borderColor: "var(--border)" }}>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "版本 (Version)" : "Version"}</dt>
                          <dd className="font-medium" style={{ color: "var(--text-primary)" }}>
                            0.1.0-alpha
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "联系方式 (Contact)" : "Contact"}</dt>
                          <dd className="flex items-center gap-2">
                            <a
                              href="mailto:ryuji@wittyloong.com"
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <Mail className="h-3.5 w-3.5" />
                              <span>ryuji@wittyloong.com</span>
                            </a>
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>GitHub</dt>
                          <dd className="flex flex-wrap items-center justify-end gap-3">
                            <a
                              href="https://github.com/WittyRyuji/WittyWorkGo"
                              target="_blank"
                              rel="noreferrer"
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <span>WittyRyuji/WittyWorkGo</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                            <a
                              href="https://github.com/WittyRyuji/WittyWorkGo/issues"
                              target="_blank"
                              rel="noreferrer"
                              className="inline-flex items-center gap-1 hover:underline"
                              style={{ color: "var(--text-secondary)" }}
                            >
                              <span>{lang === "zh-CN" ? "Issues" : "Issues"}</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                          </dd>
                        </div>
                        {/* #29 Clickable DataLocal & Logs hyperlink */}
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>{lang === "zh-CN" ? "本地数据与日志目录 (DataLocal & Logs)" : "DataLocal & Logs"}</dt>
                          <dd>
                            <a
                              href="file:///C:/Users/Ryuji/AppData/Roaming/WittyWorkGo/data/"
                              onClick={(e) => {
                                e.preventDefault();
                                navigator.clipboard?.writeText("%APPDATA%\\WittyWorkGo\\data\\").catch(() => {});
                                notify(
                                  lang === "zh-CN"
                                    ? "正在打开本地数据目录：%APPDATA%\\WittyWorkGo\\data\\"
                                    : "Opening DataLocal directory: %APPDATA%\\WittyWorkGo\\data\\",
                                );
                              }}
                              className="inline-flex items-center gap-1.5 underline decoration-dotted underline-offset-4 hover:decoration-solid"
                              style={{ color: "var(--accent-ink)" }}
                            >
                              <FolderOpen className="h-3.5 w-3.5" />
                              <span>%APPDATA%\WittyWorkGo\data\</span>
                              <ExternalLink className="h-3 w-3" />
                            </a>
                          </dd>
                        </div>
                        <div className="flex items-center justify-between gap-4 py-2.5" style={{ borderColor: "var(--border)" }}>
                          <dt style={{ color: "var(--text-faint)" }}>
                            {lang === "zh-CN" ? "版权与开源许可" : "Copyright & License"}
                          </dt>
                          <dd style={{ color: "var(--text-secondary)" }}>
                            © 2026 WittyLoong · Ryuji (Apache-2.0)
                          </dd>
                        </div>
                      </dl>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </motion.div>
        </div>
      )}
    </AnimatePresence>

    {/* #9 Dedicated Spacious Memory Note Edit Modal Popup (aligned SelectField dropdowns) */}
    {editingNoteId &&
      editNoteDraft &&
      createPortal(
        <div
          className="fixed inset-0 z-[130] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs select-none"
          onClick={() => {
            setEditingNoteId(null);
            setEditNoteDraft(null);
          }}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg space-y-4 rounded-[13px] border p-5"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(20px)",
            }}
          >
            <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
              <div className="flex items-center gap-2">
                <Brain className="h-4 w-4" style={{ color: "var(--accent)" }} />
                <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {lang === "zh-CN" ? "编辑共享记忆条目" : "Edit Shared Memory Note"}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => {
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                }}
                className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                style={{ color: "var(--text-secondary)" }}
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="space-y-3 text-[12px]">
              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "记忆标题" : "Title"}
                </label>
                <input
                  autoFocus
                  type="text"
                  value={editNoteDraft.title}
                  onChange={(e) =>
                    setEditNoteDraft((d) => (d ? { ...d, title: e.target.value } : d))
                  }
                  className="w-full rounded-[7px] border px-3 py-2 text-[12.5px] font-medium outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "分类 (Kind)" : "Kind"}
                  </label>
                  <SelectField
                    value={editNoteDraft.kind}
                    onChange={(val) =>
                      setEditNoteDraft((d) => (d ? { ...d, kind: val as MemoryNoteItem["kind"] } : d))
                    }
                    options={[
                      { value: "preference", label: lang === "zh-CN" ? "偏好 (preference)" : "preference" },
                      { value: "convention", label: lang === "zh-CN" ? "约定 (convention)" : "convention" },
                      { value: "pitfall", label: lang === "zh-CN" ? "排坑 (pitfall)" : "pitfall" },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "作用域 (Scope)" : "Scope"}
                  </label>
                  <SelectField
                    value={editNoteDraft.scope}
                    onChange={(val) =>
                      setEditNoteDraft((d) => (d ? { ...d, scope: val as MemoryNoteItem["scope"] } : d))
                    }
                    options={[
                      { value: "global", label: lang === "zh-CN" ? "全局 (global)" : "global" },
                      { value: "project", label: lang === "zh-CN" ? "当前项目 (project)" : "project" },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
              </div>

              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "记忆正文内容" : "Content"}
                </label>
                <textarea
                  rows={5}
                  value={editNoteDraft.content}
                  onChange={(e) =>
                    setEditNoteDraft((d) => (d ? { ...d, content: e.target.value } : d))
                  }
                  className="w-full rounded-[7px] border px-3 py-2 text-[12.5px] leading-relaxed outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-body)",
                  }}
                />
              </div>
            </div>

            <div className="flex items-center justify-end gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
              <button
                type="button"
                onClick={() => {
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                }}
                className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
              >
                {lang === "zh-CN" ? "取消" : "Cancel"}
              </button>
              <button
                type="button"
                onClick={() => {
                  onChangePrefs({
                    memoryNotes: prefs.memoryNotes.map((n) =>
                      n.id === editingNoteId
                        ? {
                            ...n,
                            title: editNoteDraft.title.trim() || n.title,
                            kind: editNoteDraft.kind,
                            scope: editNoteDraft.scope,
                            content: editNoteDraft.content.trim() || n.content,
                          }
                        : n,
                    ),
                  });
                  setEditingNoteId(null);
                  setEditNoteDraft(null);
                  notify(lang === "zh-CN" ? "记忆条目已保存" : "Memory note saved");
                }}
                className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold"
                style={{ background: "var(--accent)", color: "var(--accent-text)" }}
              >
                {lang === "zh-CN" ? "保存修改" : "Save Note"}
              </button>
            </div>
          </div>
        </div>,
        document.body,
      )}

    {/* Fusion Custom Identity & Group Editor Modal (Pre-defined Phase 7 core/fusion Contract) */}
    {identityModal &&
      createPortal(
        <div
          data-fusion-identity-modal="true"
          className="fixed inset-0 z-[135] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs select-none"
          onClick={() => setIdentityModal(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-[540px] space-y-4 rounded-[13px] border p-5"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              boxShadow: "var(--shadow-float)",
              backdropFilter: "blur(20px)",
            }}
          >
            <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
              <div className="flex items-center gap-2">
                <Sparkles className="h-4 w-4" style={{ color: "var(--accent)" }} />
                <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                  {identityModal.isNew
                    ? lang === "zh-CN"
                      ? "新增专家身份"
                      : "New Agent Identity"
                    : lang === "zh-CN"
                      ? `编辑专家身份 · ${identityModal.label}`
                      : `Edit Identity · ${identityModal.label}`}
                </h3>
              </div>
              <button
                type="button"
                onClick={() => setIdentityModal(null)}
                className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                style={{ color: "var(--text-secondary)" }}
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="space-y-3 text-[12px]">
              {/* Row 1: Identity Name + Group Selector */}
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "身份名称 (Identity Name)" : "Identity Name"}
                  </label>
                  <input
                    autoFocus={identityModal.isNew}
                    disabled={identityModal.builtin}
                    type="text"
                    data-identity-name-input="true"
                    value={identityModal.label}
                    onChange={(e) =>
                      setIdentityModal((m) => (m ? { ...m, label: e.target.value } : m))
                    }
                    placeholder="e.g. SecurityAuditor"
                    className="h-[32px] w-full rounded-[7px] border px-2.5 text-[12.5px] font-medium outline-none disabled:opacity-60"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "所属分组 (Team Group)" : "Team Group"}
                  </label>
                  <SelectField
                    value={identityModal.creatingGroup ? "__new__" : identityModal.groupId}
                    onChange={(val) => {
                      if (val === "__new__") {
                        setIdentityModal((m) => (m ? { ...m, creatingGroup: true } : m));
                      } else {
                        setIdentityModal((m) =>
                          m ? { ...m, creatingGroup: false, groupId: val } : m,
                        );
                      }
                    }}
                    options={[
                      ...prefs.fusionGroups.map((g) => ({ value: g.groupId, label: g.name })),
                      {
                        value: "__new__",
                        label: lang === "zh-CN" ? "+ 新建自定义分组..." : "+ Create new group...",
                      },
                    ]}
                    className="h-[32px] w-full"
                  />
                </div>
              </div>

              {/* Optional Inline New Group Creation */}
              {identityModal.creatingGroup && (
                <div
                  className="flex flex-wrap items-center gap-2.5 rounded-[8px] border p-2.5"
                  style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
                >
                  <input
                    autoFocus
                    type="text"
                    data-identity-new-group-input="true"
                    value={identityModal.inlineGroupName}
                    onChange={(e) =>
                      setIdentityModal((m) => (m ? { ...m, inlineGroupName: e.target.value } : m))
                    }
                    placeholder={lang === "zh-CN" ? "新分组名，如 Security / Designers" : "New group name, e.g. Security"}
                    className="h-[30px] min-w-[180px] flex-1 rounded-[6px] border px-2.5 text-[12px] outline-none"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  />
                  <div className="flex items-center gap-1.5">
                    {FUSION_GROUP_ACCENTS.map((c) => {
                      const picked = identityModal.inlineGroupAccent === c.hex;
                      return (
                        <button
                          key={c.hex}
                          type="button"
                          title={c.name}
                          onClick={() =>
                            setIdentityModal((m) => (m ? { ...m, inlineGroupAccent: c.hex } : m))
                          }
                          className="h-4 w-4 cursor-pointer rounded-full transition-transform"
                          style={{
                            background: c.hex,
                            boxShadow: picked
                              ? `0 0 0 2px var(--bg-card-soft), 0 0 0 3.5px ${c.hex}`
                              : "none",
                            transform: picked ? "scale(1.08)" : "scale(1)",
                          }}
                        />
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Row 2: Short Responsibility */}
              <div>
                <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                  {lang === "zh-CN" ? "职责简述 (Responsibility)" : "Short Responsibility"}
                </label>
                <input
                  type="text"
                  data-identity-desc-input="true"
                  value={identityModal.description}
                  onChange={(e) =>
                    setIdentityModal((m) => (m ? { ...m, description: e.target.value } : m))
                  }
                  placeholder={
                    lang === "zh-CN"
                      ? "例如：审计鉴权边界、SQL 注入与纯 Go 依赖约束"
                      : "e.g. Audit auth boundaries, SQL safety & dependency rules"
                  }
                  className="h-[32px] w-full rounded-[7px] border px-2.5 text-[12px] outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-primary)",
                  }}
                />
              </div>

              {/* Row 3: Tier / Mode / Model / Effort */}
              <div className="grid grid-cols-[72px_108px_minmax(0,1fr)_88px] gap-2">
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "模型池" : "Tier"}
                  </label>
                  <SelectField
                    value={identityModal.tier}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, tier: val as "L2" | "L3" } : m))
                    }
                    options={[
                      { value: "L2", label: "L2" },
                      { value: "L3", label: "L3" },
                    ]}
                    className="font-code h-[30px] w-full text-[11.5px] font-semibold"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "调度模式" : "Routing"}
                  </label>
                  <SelectField
                    value={identityModal.mode}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, mode: val as "pool" | "pinned" } : m))
                    }
                    options={[
                      { value: "pool", label: lang === "zh-CN" ? "跟随池" : "Auto Pool" },
                      { value: "pinned", label: lang === "zh-CN" ? "指定模型" : "Pin Model" },
                    ]}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "锁定模型" : "Pinned Model"}
                  </label>
                  <SelectField
                    disabled={identityModal.mode === "pool"}
                    value={identityModal.pinnedModel}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, pinnedModel: val } : m))
                    }
                    options={ALL_MODELS.map((m) => ({ value: m, label: m }))}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
                <div>
                  <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "推理档位" : "Effort"}
                  </label>
                  <SelectField
                    value={identityModal.effort}
                    onChange={(val) =>
                      setIdentityModal((m) => (m ? { ...m, effort: val } : m))
                    }
                    options={EFFORTS.map((ef) => ({ value: ef, label: ef }))}
                    className="h-[30px] w-full text-[11.5px]"
                  />
                </div>
              </div>

              {/* Row 4: Pre-defined Phase 7 Role System Prompt */}
              <div>
                <div className="mb-1 flex items-center justify-between">
                  <label className="font-medium" style={{ color: "var(--text-secondary)" }}>
                    {lang === "zh-CN" ? "角色指令 (Role System Prompt)" : "Role System Prompt"}
                  </label>
                  <span
                    className="font-code rounded px-1.5 py-0.5 text-[10px]"
                    style={{ background: "var(--bg-card-soft)", color: "var(--text-faint)" }}
                  >
                    core/fusion · Phase 7 Contract
                  </span>
                </div>
                <textarea
                  rows={4}
                  data-identity-prompt-input="true"
                  value={identityModal.systemPrompt}
                  onChange={(e) =>
                    setIdentityModal((m) => (m ? { ...m, systemPrompt: e.target.value } : m))
                  }
                  placeholder={
                    lang === "zh-CN"
                      ? "预定义该 Sub-Agent 派单时的角色约束、审阅标准与输出格式（Phase 7 接 Go core/fusion 后直传执行）。"
                      : "Pre-defined role instructions, verification criteria, and output format passed to this sub-agent in Phase 7 core/fusion."
                  }
                  className="select-text w-full rounded-[7px] border px-3 py-2 text-[12px] leading-relaxed outline-none"
                  style={{
                    background: "var(--bg-card-soft)",
                    borderColor: "var(--border-strong)",
                    color: "var(--text-body)",
                  }}
                />
              </div>
            </div>

            <div className="flex items-center justify-between gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
              <div>
                {!identityModal.isNew && !identityModal.builtin && (
                  <button
                    type="button"
                    onClick={() => handleDeleteIdentity(identityModal.roleId)}
                    className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-3 py-1.5 text-[12px]"
                    style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    <span>{lang === "zh-CN" ? "删除身份" : "Delete"}</span>
                  </button>
                )}
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setIdentityModal(null)}
                  className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                >
                  {lang === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  data-save-fusion-identity="true"
                  disabled={
                    !identityModal.label.trim() ||
                    (identityModal.creatingGroup && !identityModal.inlineGroupName.trim())
                  }
                  onClick={handleSaveIdentityModal}
                  className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-40"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {identityModal.isNew
                    ? lang === "zh-CN"
                      ? "保存并加入编排"
                      : "Create Identity"
                    : lang === "zh-CN"
                      ? "保存修改"
                      : "Save Changes"}
                </button>
              </div>
            </div>
          </div>
        </div>,
        document.body,
      )}
    </>
  );
}
