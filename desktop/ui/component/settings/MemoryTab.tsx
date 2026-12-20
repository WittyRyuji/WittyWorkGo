import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { BellOff, Brain, CheckCheck, Pencil, Trash2, X } from "lucide-react";
import type { LanguageCode, MemoryNoteItem, RuntimePreferences } from "../../bridge/types";
import { SelectField } from "../SelectField";
import { type NotifyFn, SettingRow, ToggleSwitch } from "./shared";

const LazyMemoryStarMap = lazy(() =>
  import("../MemoryStarMap").then((m) => ({ default: m.MemoryStarMap })),
);
import { LazyErrorBoundary } from "../LazyErrorBoundary";

interface MemoryTabProps {
  lang: LanguageCode;
  resolvedTheme: "light" | "dark";
  prefs: RuntimePreferences;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  notify: NotifyFn;
}

export function MemoryTab({
  lang,
  resolvedTheme,
  prefs,
  onChangePrefs,
  notify,
}: MemoryTabProps) {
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

  useEffect(() => {
    if (!editingNoteId || !editNoteDraft) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="listbox"], [data-global-edit-menu="true"]')) return;
      e.preventDefault();
      e.stopPropagation();
      setEditingNoteId(null);
      setEditNoteDraft(null);
    };
    window.addEventListener("keydown", onEsc, true);
    return () => window.removeEventListener("keydown", onEsc, true);
  }, [editingNoteId, editNoteDraft]);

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

  return (
    <>
      <div>
        <div
          className="mb-3 rounded-[9px] border px-3 py-2 text-[11.5px] leading-relaxed"
          style={{
            background: "var(--accent-tint)",
            borderColor: "var(--border-active)",
            color: "var(--text-secondary)",
          }}
        >
          <span className="font-semibold" style={{ color: "var(--accent-ink)" }}>
            {lang === "zh-CN" ? "Phase 6 预览界面 · " : "Phase 6 Preview · "}
          </span>
          {lang === "zh-CN"
            ? "共享本地记忆库（core/memory：L0/L1 与 FTS5 检索）将在 Phase 6 正式接线持久化，当前页面仅用于预览交互布局，改动不会跨重启持久化。"
            : "Local shared memory persistence (core/memory L0/L1 & FTS5 recall) activates in Phase 6; controls here are preview-only in P3.5 and changes will not persist across restarts."}
        </div>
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

            <LazyErrorBoundary
              lang={lang}
              fallbackLabel={
                lang === "zh-CN" ? "3D 记忆星图加载失败" : "Failed to load 3D Memory Star Map"
              }
            >
              <Suspense
                fallback={
                  <div
                    className="mb-3 flex h-[220px] items-center justify-center rounded-[10px] border text-[12px]"
                    style={{
                      background: "var(--bg-card-soft)",
                      borderColor: "var(--border)",
                      color: "var(--text-faint)",
                    }}
                  >
                    {lang === "zh-CN" ? "正在加载 3D 记忆星图..." : "Loading 3D Memory Star Map..."}
                  </div>
                }
              >
                <LazyMemoryStarMap
                  lang={lang}
                  resolvedTheme={resolvedTheme}
                  notes={prefs.memoryNotes}
                  selectedId={selectedNoteId}
                  matchIds={matchIds}
                  onSelect={setSelectedNoteId}
                />
              </Suspense>
            </LazyErrorBoundary>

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

      {/* #9 Dedicated Spacious Memory Note Edit Modal Popup (aligned SelectField dropdowns) */}
      {editingNoteId &&
        editNoteDraft &&
        createPortal(
          <div
            role="dialog"
            aria-modal="true"
            data-witty-overlay="true"
            data-settings-submodal="true"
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
    </>
  );
}
