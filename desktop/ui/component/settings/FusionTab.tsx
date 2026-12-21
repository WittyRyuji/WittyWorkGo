import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { AlertCircle, Pencil, Plus, RefreshCw, Sparkles, Trash2, X } from "lucide-react";
import type {
  FusionGroupSpec,
  FusionRoleBinding,
  LanguageCode,
  ProviderSummary,
  RuntimePreferences,
} from "../../bridge/types";
import {
  type UnifiedModelOption,
  evaluateFusionReadiness,
  normalizeEffortKey,
} from "../../bridge/mappers";
import { SelectField, type SelectOption } from "../SelectField";
import { type NotifyFn, SettingRow } from "./shared";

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

interface FusionTabProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  liveBackend: boolean;
  refreshingProviders: boolean;
  setRefreshingProviders: (next: boolean) => void;
  unifiedModelOptions: UnifiedModelOption[];
  modelOptionsWithCurrent: (current?: string, statusSuffix?: string) => UnifiedModelOption[];
  effortOptionsFor: (modelKey?: string) => SelectOption[];
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onRefreshProviders?: () => Promise<void>;
  notify: NotifyFn;
}

export function FusionTab({
  lang,
  resolvedTheme,
  prefs,
  providers,
  liveBackend,
  refreshingProviders,
  setRefreshingProviders,
  unifiedModelOptions,
  modelOptionsWithCurrent,
  effortOptionsFor,
  onChangePrefs,
  onRefreshProviders,
  notify,
}: FusionTabProps) {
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

  useEffect(() => {
    if (!identityModal) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="listbox"], [data-global-edit-menu="true"]')) return;
      e.preventDefault();
      e.stopPropagation();
      setIdentityModal(null);
    };
    window.addEventListener("keydown", onEsc, true);
    return () => window.removeEventListener("keydown", onEsc, true);
  }, [identityModal]);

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
      pinnedModel: unifiedModelOptions[0]?.value || "",
      effort: "medium",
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
      <div className="space-y-4">
        <div
          className="rounded-[9px] border px-3 py-2 text-[11.5px] leading-relaxed"
          style={{
            background: "var(--accent-tint)",
            borderColor: "var(--border-active)",
            color: "var(--text-secondary)",
          }}
        >
          <span className="font-semibold" style={{ color: "var(--accent-ink)" }}>
            {lang === "zh-CN" ? "Phase 7 编排配置预览 · " : "Phase 7 Orchestration Preview · "}
          </span>
          {lang === "zh-CN"
            ? "当前 Phase 3.5 已生效 L1 主模型选择与故障自动降级；L2/L3 多模型席位并行派工、成本偏好滑块与步数/秒数预算引擎将在 Phase 7（core/fusion）正式激活。"
            : "L1 Main model selection and failover are live in Phase 3.5; L2/L3 multi-model seat dispatch, cost-preference slider, and step/time budget enforcement activate in Phase 7 (core/fusion)."}
        </div>

        <p className="text-[12px] leading-relaxed" style={{ color: "var(--text-secondary)" }}>
          {lang === "zh-CN"
            ? "三层协同编排：L1 主模型负责拆解与终审，L2 工作模型池执行 Sub-Agent 编码与校验工单，L3 轻量模型池处理观察与快捷任务。"
            : "3-tier orchestration: L1 Main decomposes & verifies, L2 Worker Pool runs Sub-Agent coding/verification orders, L3 Light Pool handles fast observation & lookup."}
        </p>

        {liveBackend &&
          (() => {
            const fr = evaluateFusionReadiness(
              providers,
              {
                fusionMain: prefs.fusionMain,
                fusionWorkers: prefs.fusionWorkers,
                fusionLights: prefs.fusionLights,
                hiddenModels: prefs.hiddenModels,
              },
              lang,
            );
            if (fr.ready && !fr.hasFailover) return null;
            const isBlocked = !fr.ready;
            return (
              <div
                data-fusion-readiness-banner="true"
                className="flex flex-wrap items-center justify-between gap-2 rounded-[9px] border px-3.5 py-2 text-[11.5px]"
                style={{
                  background: isBlocked
                    ? "var(--status-err-bg)"
                    : resolvedTheme === "dark"
                      ? "rgba(245, 158, 11, 0.14)"
                      : "rgba(245, 158, 11, 0.09)",
                  borderColor: isBlocked
                    ? "rgba(209, 59, 75, 0.32)"
                    : "rgba(217, 119, 6, 0.34)",
                  color: isBlocked
                    ? "var(--status-err)"
                    : resolvedTheme === "dark"
                      ? "#fbbf24"
                      : "#b45309",
                }}
              >
                <span className="flex min-w-0 items-center gap-1.5">
                  <AlertCircle className="h-3.5 w-3.5 shrink-0" />
                  <span>
                    {isBlocked
                      ? fr.blockReason
                      : fr.failoverNotes.join(lang === "zh-CN" ? "；" : "; ")}
                  </span>
                </span>
                {onRefreshProviders && (
                  <button
                    type="button"
                    disabled={refreshingProviders}
                    onClick={async () => {
                      setRefreshingProviders(true);
                      try {
                        await onRefreshProviders();
                      } finally {
                        setRefreshingProviders(false);
                      }
                    }}
                    className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  >
                    <RefreshCw className={`h-3 w-3${refreshingProviders ? " animate-spin" : ""}`} />
                    <span>{lang === "zh-CN" ? "重新检测" : "Retry"}</span>
                  </button>
                )}
              </div>
            );
          })()}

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
                options={modelOptionsWithCurrent(prefs.fusionMain.model)}
                className="h-[32px] w-[252px]"
              />
              <SelectField
                value={normalizeEffortKey(prefs.fusionMain.effort) || "high"}
                onChange={(val) =>
                  onChangePrefs({ fusionMain: { ...prefs.fusionMain, effort: val } })
                }
                options={effortOptionsFor(prefs.fusionMain.model)}
                className="h-[32px] w-[118px]"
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
                    options={modelOptionsWithCurrent(slot.model)}
                    className="h-[30px] w-full"
                  />
                  <SelectField
                    value={normalizeEffortKey(slot.effort) || "medium"}
                    onChange={(val) => {
                      const next = [...prefs.fusionWorkers];
                      next[idx] = { ...slot, effort: val };
                      onChangePrefs({ fusionWorkers: next });
                    }}
                    options={effortOptionsFor(slot.model)}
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
                  fusionWorkers: [
                    ...prefs.fusionWorkers,
                    { model: unifiedModelOptions[0]?.value || "", effort: "medium" },
                  ],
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
                    options={modelOptionsWithCurrent(slot.model)}
                    className="h-[30px] w-full"
                  />
                  <SelectField
                    value={normalizeEffortKey(slot.effort) || "low"}
                    onChange={(val) => {
                      const next = [...prefs.fusionLights];
                      next[idx] = { ...slot, effort: val };
                      onChangePrefs({ fusionLights: next });
                    }}
                    options={effortOptionsFor(slot.model)}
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
                  fusionLights: [
                    ...prefs.fusionLights,
                    { model: unifiedModelOptions[0]?.value || "", effort: "low" },
                  ],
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
                      className="grid grid-cols-[minmax(0,1.15fr)_58px_98px_minmax(0,1.35fr)_80px_56px] items-center gap-1.5 py-2.5 first:pt-0 last:pb-0"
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
                        options={modelOptionsWithCurrent(role.pinnedModel)}
                        className="h-[28px] w-full text-[11.5px]"
                        style={{ borderColor: "var(--border)" }}
                      />
                      <SelectField
                        disabled={role.mode === "pool"}
                        value={normalizeEffortKey(role.effort) || "medium"}
                        onChange={(val) => updateRoleBinding(role.roleId, { effort: val })}
                        options={effortOptionsFor(role.mode === "pinned" ? role.pinnedModel : prefs.fusionMain.model)}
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

      {/* Fusion Custom Identity & Group Editor Modal (Pre-defined Phase 7 core/fusion Contract) */}
      {identityModal &&
        createPortal(
          <div
            role="dialog"
            aria-modal="true"
            data-witty-overlay="true"
            data-settings-submodal="true"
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
                      options={modelOptionsWithCurrent(identityModal.pinnedModel)}
                      className="h-[30px] w-full text-[11.5px]"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {lang === "zh-CN" ? "推理档位" : "Effort"}
                    </label>
                    <SelectField
                      disabled={identityModal.mode === "pool"}
                      value={normalizeEffortKey(identityModal.effort) || "medium"}
                      onChange={(val) =>
                        setIdentityModal((m) => (m ? { ...m, effort: val } : m))
                      }
                      options={effortOptionsFor(identityModal.mode === "pinned" ? identityModal.pinnedModel : prefs.fusionMain.model)}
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
