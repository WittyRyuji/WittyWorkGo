// Unified glass modal for mounting an existing folder or creating a new project directory on disk.
import type { Dispatch, SetStateAction } from "react";
import { AnimatePresence, motion } from "motion/react";
import { FolderOpen, FolderPlus, X } from "lucide-react";
import { desktopApi, type WorkspaceDTO } from "../bridge/client";
import type { InterfaceSettings } from "../bridge/types";

export interface ProjectModalState {
  mode: "existing" | "create";
  existingPath: string;
  parentPath: string;
  folderName: string;
  busy: boolean;
  error: string;
}

export interface NewProjectModalProps {
  projectModal: ProjectModalState | null;
  setProjectModal: Dispatch<SetStateAction<ProjectModalState | null>>;
  settings: InterfaceSettings;
  isNativeWails: boolean;
  workspaces: WorkspaceDTO[];
  activeWorkspaceId: string;
  joinProjectPath: (parent: string, folder: string) => string;
  handleSubmitProjectModal: () => Promise<void>;
}

export function NewProjectModal({
  projectModal,
  setProjectModal,
  settings,
  isNativeWails,
  workspaces,
  activeWorkspaceId,
  joinProjectPath,
  handleSubmitProjectModal,
}: NewProjectModalProps) {
  return (
      <AnimatePresence>
        {projectModal && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="fixed inset-0 z-[92] flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
            onClick={() => !projectModal.busy && setProjectModal(null)}
          >
            <motion.div
              data-project-modal="true"
              initial={{ opacity: 0, scale: 0.96, y: 8 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.96, y: 8 }}
              transition={{ duration: 0.2, ease: [0.22, 1, 0.36, 1] }}
              onClick={(e) => e.stopPropagation()}
              className="w-full max-w-md space-y-4 rounded-[13px] border p-5 select-none"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                boxShadow: "var(--shadow-float)",
                backdropFilter: "blur(20px)",
              }}
            >
              <div className="flex items-center justify-between border-b pb-3" style={{ borderColor: "var(--border)" }}>
                <div className="flex items-center gap-2">
                  <FolderPlus className="h-4 w-4" style={{ color: "var(--accent)" }} />
                  <h3 className="text-[14px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {settings.language === "zh-CN" ? "新建或挂载项目" : "Add or Create Project"}
                  </h3>
                </div>
                <button
                  type="button"
                  onClick={() => !projectModal.busy && setProjectModal(null)}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded-md"
                  style={{ color: "var(--text-secondary)" }}
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              <div className="flex items-center justify-between text-[11.5px]">
                <span style={{ color: "var(--text-secondary)" }}>
                  {settings.language === "zh-CN" ? "目标工作区" : "Target Workspace"}
                </span>
                <span
                  className="font-code rounded-full border px-2 py-0.5 text-[11px] font-medium"
                  style={{
                    background: "var(--accent-tint)",
                    borderColor: "var(--border-active)",
                    color: "var(--accent-ink)",
                  }}
                >
                  {workspaces.find((w) => w.id === activeWorkspaceId)?.name || "Default"}
                </span>
              </div>

              <div
                className="grid grid-cols-2 gap-1 rounded-[8px] border p-1 text-[12px]"
                style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
              >
                <button
                  type="button"
                  onClick={() => setProjectModal((m) => (m ? { ...m, mode: "existing", error: "" } : null))}
                  className="cursor-pointer rounded-[6px] px-2.5 py-1.5 font-medium transition-colors"
                  style={{
                    background: projectModal.mode === "existing" ? "var(--bg-card)" : "transparent",
                    color: projectModal.mode === "existing" ? "var(--accent-ink)" : "var(--text-secondary)",
                    boxShadow: projectModal.mode === "existing" ? "var(--shadow-card)" : "none",
                  }}
                >
                  {settings.language === "zh-CN" ? "挂载已有目录" : "Mount Existing Folder"}
                </button>
                <button
                  type="button"
                  onClick={() => setProjectModal((m) => (m ? { ...m, mode: "create", error: "" } : null))}
                  className="cursor-pointer rounded-[6px] px-2.5 py-1.5 font-medium transition-colors"
                  style={{
                    background: projectModal.mode === "create" ? "var(--bg-card)" : "transparent",
                    color: projectModal.mode === "create" ? "var(--accent-ink)" : "var(--text-secondary)",
                    boxShadow: projectModal.mode === "create" ? "var(--shadow-card)" : "none",
                  }}
                >
                  {settings.language === "zh-CN" ? "新建真实项目" : "Create New Project"}
                </button>
              </div>

              {projectModal.mode === "existing" ? (
                <div className="space-y-2 text-[12px]">
                  <label className="block font-medium" style={{ color: "var(--text-secondary)" }}>
                    {settings.language === "zh-CN" ? "本地项目文件夹路径" : "Existing Local Folder Path"}
                  </label>
                  <div className="flex items-center gap-2">
                    <input
                      autoFocus
                      type="text"
                      value={projectModal.existingPath}
                      onChange={(e) =>
                        setProjectModal((m) => (m ? { ...m, existingPath: e.target.value, error: "" } : null))
                      }
                      onKeyDown={(e) => {
                        if (e.key === "Enter") void handleSubmitProjectModal();
                      }}
                      placeholder="D:\Development\MyProject"
                      className="font-code min-w-0 flex-1 rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />
                    {isNativeWails && (
                      <button
                        type="button"
                        onClick={async () => {
                          const picked = await desktopApi.window.pickDirectory("Select Existing Project Folder");
                          if (picked && !picked.cancelled && picked.path) {
                            setProjectModal((m) => (m ? { ...m, existingPath: picked.path, error: "" } : null));
                          }
                        }}
                        className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-primary)",
                        }}
                      >
                        <FolderOpen className="h-3.5 w-3.5" />
                        <span>{settings.language === "zh-CN" ? "浏览" : "Browse"}</span>
                      </button>
                    )}
                  </div>
                </div>
              ) : (
                <div className="space-y-3 text-[12px]">
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "父级目录位置" : "Parent Directory"}
                    </label>
                    <div className="flex items-center gap-2">
                      <input
                        autoFocus
                        type="text"
                        value={projectModal.parentPath}
                        onChange={(e) =>
                          setProjectModal((m) => (m ? { ...m, parentPath: e.target.value, error: "" } : null))
                        }
                        placeholder="D:\Development"
                        className="font-code min-w-0 flex-1 rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border-strong)",
                          color: "var(--text-primary)",
                        }}
                      />
                      {isNativeWails && (
                        <button
                          type="button"
                          onClick={async () => {
                            const picked = await desktopApi.window.pickDirectory("Select Parent Folder");
                            if (picked && !picked.cancelled && picked.path) {
                              setProjectModal((m) => (m ? { ...m, parentPath: picked.path, error: "" } : null));
                            }
                          }}
                          className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[7px] border px-2.5 py-1.5 text-[12px] font-medium"
                          style={{
                            background: "var(--bg-card-soft)",
                            borderColor: "var(--border-strong)",
                            color: "var(--text-primary)",
                          }}
                        >
                          <FolderOpen className="h-3.5 w-3.5" />
                          <span>{settings.language === "zh-CN" ? "选择" : "Browse"}</span>
                        </button>
                      )}
                    </div>
                  </div>
                  <div>
                    <label className="mb-1 block font-medium" style={{ color: "var(--text-secondary)" }}>
                      {settings.language === "zh-CN" ? "新项目文件夹名称" : "New Project Folder Name"}
                    </label>
                    <input
                      type="text"
                      value={projectModal.folderName}
                      onChange={(e) =>
                        setProjectModal((m) => (m ? { ...m, folderName: e.target.value, error: "" } : null))
                      }
                      onKeyDown={(e) => {
                        if (e.key === "Enter") void handleSubmitProjectModal();
                      }}
                      placeholder="my-witty-project"
                      className="font-code w-full rounded-[7px] border px-3 py-1.5 text-[12px] outline-none"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border-strong)",
                        color: "var(--text-primary)",
                      }}
                    />
                  </div>
                  {joinProjectPath(projectModal.parentPath, projectModal.folderName) && (
                    <div
                      className="font-code truncate rounded-[7px] border px-2.5 py-1.5 text-[11px]"
                      style={{
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border)",
                        color: "var(--text-secondary)",
                      }}
                    >
                      {settings.language === "zh-CN" ? "将在磁盘新建: " : "Will create: "}
                      <span style={{ color: "var(--text-primary)" }}>
                        {joinProjectPath(projectModal.parentPath, projectModal.folderName)}
                      </span>
                    </div>
                  )}
                </div>
              )}

              {projectModal.error && (
                <div
                  className="rounded-[7px] border px-3 py-2 text-[11.5px]"
                  style={{
                    background: "var(--status-err-bg)",
                    borderColor: "rgba(209, 59, 75, 0.35)",
                    color: "var(--status-err)",
                  }}
                >
                  {projectModal.error}
                </div>
              )}

              <div className="flex items-center justify-end gap-2 border-t pt-3" style={{ borderColor: "var(--border)" }}>
                <button
                  type="button"
                  disabled={projectModal.busy}
                  onClick={() => setProjectModal(null)}
                  className="calm-ctl cursor-pointer rounded-[7px] border px-3.5 py-1.5 text-[12px]"
                  style={{ borderColor: "var(--border-strong)", color: "var(--text-secondary)" }}
                >
                  {settings.language === "zh-CN" ? "取消" : "Cancel"}
                </button>
                <button
                  type="button"
                  disabled={projectModal.busy}
                  onClick={() => void handleSubmitProjectModal()}
                  className="cursor-pointer rounded-[7px] px-4 py-1.5 text-[12px] font-semibold disabled:opacity-50"
                  style={{ background: "var(--accent)", color: "var(--accent-text)" }}
                >
                  {projectModal.busy
                    ? settings.language === "zh-CN"
                      ? "处理中..."
                      : "Working..."
                    : projectModal.mode === "create"
                      ? settings.language === "zh-CN"
                        ? "创建目录并挂载"
                        : "Create & Mount"
                      : settings.language === "zh-CN"
                        ? "挂载项目"
                        : "Mount Folder"}
                </button>
              </div>
            </motion.div>
          </motion.div>
        )}
      </AnimatePresence>
  );
}
