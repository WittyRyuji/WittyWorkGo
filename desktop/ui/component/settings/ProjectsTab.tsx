import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import type { LanguageCode, RuntimePreferences } from "../../bridge/types";
import type { NotifyFn } from "./shared";

interface ProjectsTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  isNativeWails?: boolean;
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onPickProjectDirectory?: () => Promise<string | null>;
  onAddProjectPath?: (localPath: string, fallbackName?: string) => Promise<void> | void;
  onRemoveProject?: (projectId: string) => Promise<void> | void;
  notify: NotifyFn;
}

export function ProjectsTab({
  lang,
  prefs,
  isNativeWails,
  onChangePrefs,
  onPickProjectDirectory,
  onAddProjectPath,
  onRemoveProject,
  notify,
}: ProjectsTabProps) {
  const [addingProjectModal, setAddingProjectModal] = useState(false);
  const [newProjectNameInput, setNewProjectNameInput] = useState("");
  const [newProjectPath, setNewProjectPath] = useState("");

  return (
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
              onClick={() => {
                if (onRemoveProject) {
                  void onRemoveProject(proj.id);
                } else {
                  onChangePrefs({
                    projects: prefs.projects.filter((p) => p.id !== proj.id),
                  });
                }
              }}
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
          onClick={async () => {
            if (isNativeWails && onPickProjectDirectory && onAddProjectPath) {
              try {
                const picked = await onPickProjectDirectory();
                if (picked) {
                  await onAddProjectPath(picked);
                  notify(
                    lang === "zh-CN"
                      ? `已挂载项目：${picked}`
                      : `Mounted project: ${picked}`,
                  );
                }
              } catch (err) {
                notify(String(err instanceof Error ? err.message : err));
              }
              return;
            }
            setAddingProjectModal((v) => !v);
          }}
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
                onClick={async () => {
                  const name = newProjectNameInput.trim() || "NewWorkspace";
                  const path = newProjectPath.trim() || `D:\\Development\\${name}`;
                  try {
                    if (onAddProjectPath) {
                      await onAddProjectPath(path, name);
                    } else {
                      onChangePrefs({
                        projects: [
                          ...prefs.projects,
                          { id: `proj-${Date.now()}`, name, path, branch: "main" },
                        ],
                      });
                    }
                    setNewProjectNameInput("");
                    setNewProjectPath("");
                    setAddingProjectModal(false);
                    notify(lang === "zh-CN" ? `已挂载项目 ${name}` : `Added project ${name}`);
                  } catch (err) {
                    notify(String(err instanceof Error ? err.message : err), "error");
                  }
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
  );
}
