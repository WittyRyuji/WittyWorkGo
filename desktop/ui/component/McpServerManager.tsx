// SecretBox-encrypted custom MCP server CRUD manager backed by <DataLocal>/auth/mcp.json.
import { useEffect, useState } from "react";
import { Lock, Pencil, Plus, Trash2, X } from "lucide-react";
import { desktopApi, isLiveBackend, type MCPServerDTO } from "../bridge/events";
import type { ConnectionItem, LanguageCode } from "../bridge/types";

interface SecretKVRow {
  key: string;
  value: string;
  existing?: boolean;
}

interface McpServerManagerProps {
  lang: LanguageCode;
  discoveredServers?: ConnectionItem[];
  openComposer: boolean;
  onCloseComposer: () => void;
  onNotify: (msg: string) => void;
}

export function McpServerManager({
  lang,
  discoveredServers = [],
  openComposer,
  onCloseComposer,
  onNotify,
}: McpServerManagerProps) {
  const zh = lang === "zh-CN";
  const [servers, setServers] = useState<MCPServerDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  const [editingId, setEditingId] = useState<string>("");
  const [showForm, setShowForm] = useState(false);
  const [name, setName] = useState("");
  const [transport, setTransport] = useState<"stdio" | "http" | "sse">("stdio");
  const [command, setCommand] = useState("");
  const [argsText, setArgsText] = useState("");
  const [cwd, setCwd] = useState("");
  const [url, setUrl] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [secretRows, setSecretRows] = useState<SecretKVRow[]>([]);

  const loadServers = async () => {
    if (!isLiveBackend()) return;
    setLoading(true);
    try {
      const list = await desktopApi.settings.listMcpServers();
      setServers(Array.isArray(list) ? list : []);
    } catch {
      // Non-fatal in mock/offline mode.
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadServers();
  }, []);

  useEffect(() => {
    if (openComposer) {
      resetForm();
      setShowForm(true);
    }
  }, [openComposer]);

  const resetForm = () => {
    setEditingId("");
    setName("");
    setTransport("stdio");
    setCommand("");
    setArgsText("");
    setCwd("");
    setUrl("");
    setEnabled(true);
    setSecretRows([]);
  };

  const startEdit = (srv: MCPServerDTO) => {
    setEditingId(srv.id);
    setName(srv.name);
    const tr = srv.transport === "http" || srv.transport === "sse" ? srv.transport : "stdio";
    setTransport(tr);
    setCommand(srv.command ?? "");
    setArgsText((srv.args ?? []).join(" "));
    setCwd(srv.cwd ?? "");
    setUrl(srv.url ?? "");
    setEnabled(srv.enabled);
    const existingKeys = tr === "stdio" ? srv.envKeys ?? [] : srv.headerKeys ?? [];
    setSecretRows(existingKeys.map((k) => ({ key: k, value: "", existing: true })));
    setShowForm(true);
  };

  const closeForm = () => {
    setShowForm(false);
    resetForm();
    onCloseComposer();
  };

  const handleSave = async () => {
    const cleanName = name.trim();
    if (!cleanName) return;
    if (transport === "stdio" && !command.trim()) return;
    if ((transport === "http" || transport === "sse") && !url.trim()) return;

    const args = argsText
      .split(/\s+/)
      .map((s) => s.trim())
      .filter(Boolean);

    const secretMap: Record<string, string> = {};
    const keepKeys: string[] = [];
    for (const row of secretRows) {
      const k = row.key.trim();
      if (!k) continue;
      if (row.value !== "") {
        secretMap[k] = row.value;
      } else if (row.existing) {
        keepKeys.push(k);
      }
    }

    const req = {
      id: editingId || undefined,
      name: cleanName,
      transport,
      enabled,
      command: transport === "stdio" ? command.trim() : undefined,
      args: transport === "stdio" ? args : undefined,
      cwd: transport === "stdio" ? cwd.trim() || undefined : undefined,
      url: transport !== "stdio" ? url.trim() : undefined,
      env: transport === "stdio" ? secretMap : undefined,
      headers: transport !== "stdio" ? secretMap : undefined,
      keepKeys: transport === "stdio" ? keepKeys : undefined,
      keepHeaderKeys: transport !== "stdio" ? keepKeys : undefined,
    };

    setSaving(true);
    try {
      if (isLiveBackend()) {
        const saved = await desktopApi.settings.saveMcpServer(req);
        setServers((prev) => {
          const idx = prev.findIndex((x) => x.id === saved.id);
          return idx >= 0 ? prev.map((x) => (x.id === saved.id ? saved : x)) : [...prev, saved];
        });
      } else {
        const mockSaved: MCPServerDTO = {
          id: editingId || `mcp-${Date.now()}`,
          name: cleanName,
          transport,
          enabled,
          command: req.command,
          args: req.args,
          cwd: req.cwd,
          url: req.url,
          envKeys: transport === "stdio" ? [...new Set([...keepKeys, ...Object.keys(secretMap)])] : undefined,
          headerKeys: transport !== "stdio" ? [...new Set([...keepKeys, ...Object.keys(secretMap)])] : undefined,
        };
        setServers((prev) => {
          const idx = prev.findIndex((x) => x.id === mockSaved.id);
          return idx >= 0 ? prev.map((x) => (x.id === mockSaved.id ? mockSaved : x)) : [...prev, mockSaved];
        });
      }
      onNotify(
        zh
          ? `MCP 服务「${cleanName}」已加密保存至 auth/mcp.json`
          : `MCP server "${cleanName}" saved securely to auth/mcp.json`,
      );
      closeForm();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleToggle = async (srv: MCPServerDTO) => {
    const nextEnabled = !srv.enabled;
    const tr = srv.transport === "http" || srv.transport === "sse" ? srv.transport : "stdio";
    try {
      if (isLiveBackend()) {
        const saved = await desktopApi.settings.saveMcpServer({
          id: srv.id,
          name: srv.name,
          transport: tr,
          enabled: nextEnabled,
          command: srv.command,
          args: srv.args,
          cwd: srv.cwd,
          url: srv.url,
          keepKeys: srv.envKeys,
          keepHeaderKeys: srv.headerKeys,
        });
        setServers((prev) => prev.map((x) => (x.id === saved.id ? saved : x)));
      } else {
        setServers((prev) => prev.map((x) => (x.id === srv.id ? { ...x, enabled: nextEnabled } : x)));
      }
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDelete = async (srv: MCPServerDTO) => {
    try {
      if (isLiveBackend()) {
        await desktopApi.settings.deleteMcpServer(srv.id);
      }
      setServers((prev) => prev.filter((x) => x.id !== srv.id));
      onNotify(zh ? `已删除 MCP 服务「${srv.name}」` : `Deleted MCP server "${srv.name}"`);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <div className="space-y-2.5">
      {showForm && (
        <div
          className="space-y-2.5 rounded-[10px] border p-3.5"
          style={{ background: "var(--bg-card-soft)", borderColor: "var(--border-active)" }}
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-[12px] font-semibold" style={{ color: "var(--text-primary)" }}>
              <Lock className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
              <span>
                {editingId
                  ? zh
                    ? "编辑加密 MCP 服务"
                    : "Edit Encrypted MCP Server"
                  : zh
                    ? "新建加密 MCP 服务"
                    : "New Encrypted MCP Server"}
              </span>
            </div>
            <button
              type="button"
              onClick={closeForm}
              className="calm-ctl cursor-pointer rounded p-1"
              style={{ color: "var(--text-faint)" }}
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={zh ? "服务名称（如 GitHub / Postgres）" : "Server Name (e.g. GitHub)"}
              className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none sm:col-span-2"
              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
            />
            <select
              value={transport}
              onChange={(e) => {
                const next = e.target.value as "stdio" | "http" | "sse";
                setTransport(next);
              }}
              className="rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
            >
              <option value="stdio">stdio ({zh ? "本地命令" : "Local Process"})</option>
              <option value="http">http (Streamable HTTP)</option>
              <option value="sse">sse (Server-Sent Events)</option>
            </select>
          </div>

          {transport === "stdio" ? (
            <div className="space-y-2">
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <input
                  type="text"
                  value={command}
                  onChange={(e) => setCommand(e.target.value)}
                  placeholder={zh ? "命令（如 npx / uvx）" : "Command (e.g. npx)"}
                  className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                />
                <input
                  type="text"
                  value={argsText}
                  onChange={(e) => setArgsText(e.target.value)}
                  placeholder={zh ? "参数（空格分隔，如 -y @modelcontextprotocol/server-github）" : "Args (space-separated)"}
                  className="font-code rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none sm:col-span-2"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
                />
              </div>
              <input
                type="text"
                value={cwd}
                onChange={(e) => setCwd(e.target.value)}
                placeholder={zh ? "可选工作目录 (cwd)" : "Optional working directory (cwd)"}
                className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
                style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
              />
            </div>
          ) : (
            <input
              type="url"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              placeholder="https://mcp.example.com/sse"
              className="font-code w-full rounded-[6px] border px-2.5 py-1.5 text-[12px] outline-none"
              style={{ background: "var(--bg-card)", borderColor: "var(--border-strong)", color: "var(--text-primary)" }}
            />
          )}

          {/* Encrypted Env / Headers KV Editor */}
          <div className="space-y-1.5 pt-1">
            <div className="flex items-center justify-between">
              <span className="text-[11px] font-medium" style={{ color: "var(--text-secondary)" }}>
                {transport === "stdio"
                  ? zh
                    ? "加密环境变量 (Env · AES-256-GCM 密文落盘)"
                    : "Encrypted Env Variables (AES-256-GCM)"
                  : zh
                    ? "加密请求头 (Headers · 如 Authorization / X-API-Key)"
                    : "Encrypted HTTP Headers (e.g. Authorization)"}
              </span>
              <button
                type="button"
                onClick={() => setSecretRows((prev) => [...prev, { key: "", value: "" }])}
                className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px]"
                style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--accent-ink)" }}
              >
                <Plus className="h-3 w-3" />
                <span>{zh ? "添加密钥项" : "Add Key"}</span>
              </button>
            </div>
            {secretRows.map((row, idx) => (
              <div key={idx} className="grid grid-cols-1 gap-1.5 sm:grid-cols-[1fr_1.4fr_auto]">
                <input
                  type="text"
                  value={row.key}
                  onChange={(e) =>
                    setSecretRows((prev) => prev.map((r, i) => (i === idx ? { ...r, key: e.target.value } : r)))
                  }
                  placeholder={transport === "stdio" ? "GITHUB_TOKEN" : "Authorization"}
                  className="font-code rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                />
                <input
                  type="password"
                  value={row.value}
                  onChange={(e) =>
                    setSecretRows((prev) => prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)))
                  }
                  placeholder={
                    row.existing
                      ? zh
                        ? "已加密保存（留空保持不变）"
                        : "Encrypted (leave blank to keep)"
                      : zh
                        ? "输入密钥值（将自动加密）"
                        : "Secret value (encrypted at rest)"
                  }
                  className="font-code rounded-[6px] border px-2 py-1 text-[11.5px] outline-none"
                  style={{ background: "var(--bg-card)", borderColor: "var(--border)", color: "var(--text-primary)" }}
                />
                <button
                  type="button"
                  onClick={() => setSecretRows((prev) => prev.filter((_, i) => i !== idx))}
                  className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded border"
                  style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
                >
                  <Trash2 className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={closeForm}
              className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[11.5px]"
              style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
            >
              {zh ? "取消" : "Cancel"}
            </button>
            <button
              type="button"
              disabled={saving}
              onClick={() => void handleSave()}
              className="cursor-pointer rounded-[6px] px-3 py-1 text-[11.5px] font-semibold disabled:opacity-50"
              style={{ background: "var(--accent)", color: "var(--accent-text)" }}
            >
              {saving ? (zh ? "加密保存中…" : "Saving…") : zh ? "加密保存 MCP" : "Save Encrypted MCP"}
            </button>
          </div>
        </div>
      )}

      {servers.length > 0 && (
        <div className="space-y-1.5">
          <div className="flex items-center gap-1.5 text-[11px] font-medium" style={{ color: "var(--text-faint)" }}>
            <Lock className="h-3 w-3" />
            <span>
              {zh
                ? `已加密 MCP 服务（${servers.length} · auth/mcp.json）`
                : `Encrypted MCP Servers (${servers.length} · auth/mcp.json)`}
            </span>
          </div>
          {servers.map((srv) => {
            const secretKeys = srv.transport === "stdio" ? srv.envKeys ?? [] : srv.headerKeys ?? [];
            const endpointSummary =
              srv.transport === "stdio"
                ? [srv.command, ...(srv.args ?? [])].filter(Boolean).join(" ")
                : srv.url || "";
            return (
              <div
                key={srv.id}
                className="flex items-start justify-between gap-3 rounded-[9px] border px-3 py-2.5"
                style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                      {srv.name}
                    </span>
                    <span
                      className="font-code rounded px-1.5 py-0.5 text-[10px] uppercase"
                      style={{ background: "var(--accent-tint)", color: "var(--accent-ink)" }}
                    >
                      {srv.transport}
                    </span>
                    {secretKeys.map((k) => (
                      <span
                        key={k}
                        className="font-code inline-flex items-center gap-1 rounded border px-1.5 py-0 text-[10px]"
                        style={{
                          background: "var(--bg-card-soft)",
                          borderColor: "var(--border)",
                          color: "var(--text-secondary)",
                        }}
                      >
                        <Lock className="h-2.5 w-2.5" />
                        {k}
                      </span>
                    ))}
                  </div>
                  {endpointSummary && (
                    <div className="font-code truncate text-[11px]" style={{ color: "var(--text-faint)" }}>
                      {endpointSummary}
                    </div>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    title={zh ? "编辑" : "Edit"}
                    onClick={() => startEdit(srv)}
                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded border"
                    style={{ borderColor: "var(--border)", color: "var(--text-secondary)" }}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    title={zh ? "删除" : "Delete"}
                    onClick={() => void handleDelete(srv)}
                    className="calm-ctl flex h-7 w-7 cursor-pointer items-center justify-center rounded border"
                    style={{ borderColor: "var(--border)", color: "var(--status-err)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleToggle(srv)}
                    className="calm-ctl cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px] font-medium"
                    style={{
                      background: srv.enabled ? "var(--accent-tint)" : "var(--bg-card-soft)",
                      borderColor: srv.enabled ? "var(--border-active)" : "var(--border)",
                      color: srv.enabled ? "var(--accent-ink)" : "var(--text-faint)",
                    }}
                  >
                    {srv.enabled ? (zh ? "已启用" : "On") : zh ? "已停用" : "Off"}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {!loading && servers.length === 0 && !showForm && (
        <div
          className="rounded-[9px] border border-dashed px-3 py-2.5 text-[11.5px]"
          style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
        >
          {zh
            ? "尚未添加加密自定义 MCP 服务。点击右上角「添加 MCP」可配置 stdio / HTTP / SSE 及 AES-256-GCM 加密密钥。"
            : "No encrypted custom MCP servers yet. Click \"Add MCP\" above to configure stdio / HTTP / SSE with AES-256-GCM encrypted secrets."}
        </div>
      )}

      {/* Read-Only Locally Discovered MCP Servers (P3-7 unified MCP view) */}
      <div className="space-y-1.5 pt-2">
        <div className="flex items-center justify-between gap-2 text-[11px] font-medium" style={{ color: "var(--text-faint)" }}>
          <span>
            {zh
              ? `本机发现的外部 MCP 服务（只读 · ${discoveredServers.length}）`
              : `Locally Discovered MCP Servers (Read-Only · ${discoveredServers.length})`}
          </span>
        </div>
        {discoveredServers.length === 0 ? (
          <div
            className="rounded-[9px] border border-dashed px-3 py-2.5 text-[11.5px]"
            style={{ borderColor: "var(--border)", color: "var(--text-faint)" }}
          >
            {zh
              ? "未在本机其他客户端目录发现外部 MCP 配置；可点击右上角「扫描本机扩展」重新探测。"
              : "No external MCP configurations discovered on this machine. Click \"Discover Local\" above to rescan."}
          </div>
        ) : (
          discoveredServers.map((item) => (
            <div
              key={item.id}
              data-discovered-mcp="true"
              className="flex items-center justify-between gap-3 rounded-[9px] border px-3 py-2.5"
              style={{ background: "var(--bg-card-soft)", borderColor: "var(--border)" }}
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="truncate text-[12.5px] font-semibold" style={{ color: "var(--text-primary)" }}>
                    {item.name}
                  </span>
                  <span
                    className="font-code inline-flex h-[18px] shrink-0 items-center rounded-full px-2 text-[10px]"
                    style={{ background: "var(--bg-card)", color: "var(--text-faint)" }}
                  >
                    {zh ? "本机只读" : "Read-Only"}
                  </span>
                </div>
                <div className="font-code mt-0.5 truncate text-[10.5px]" style={{ color: "var(--text-faint)" }}>
                  {item.source}
                </div>
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
