// Local cold-start boot cache and theme resolver for instant desktop first-paint hydration.
import type {
  InterfaceSettings,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
} from "../../bridge/types";
export function resolveTheme(mode: InterfaceSettings["theme"]): "light" | "dark" {
  if (mode === "light" || mode === "dark") return mode;
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

export interface LiveBootCache {
  settings?: InterfaceSettings;
  providers?: ProviderSummary[];
  sessions?: SessionRecord[];
  startupBehavior?: "blank-new" | "restore-last";
  lastActiveSessionId?: string;
  defaultModel?: string;
  defaultEffort?: string;
  defaultPermission?: RuntimePreferences["defaultPermission"];
  modelEfforts?: Record<string, string>;
  disabledModelEfforts?: Record<string, string[]>;
  defaultAgentName?: string;
  defaultAgentAvatar?: string;
  openTabIds?: string[];
  activeSessionId?: string;
}

const LIVE_BOOT_CACHE_KEY = "wittyworkgo:live-boot-cache:v4";
const DISABLED_PROVIDERS_KEY = "wittyworkgo:disabled-providers:v1";

export function loadDisabledProviders(): Set<string> {
  try {
    const raw = window.localStorage.getItem(DISABLED_PROVIDERS_KEY);
    if (!raw) return new Set();
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed)
      ? new Set(parsed.filter((x): x is string => typeof x === "string" && x.length > 0))
      : new Set();
  } catch {
    return new Set();
  }
}

export function saveDisabledProviders(ids: Set<string>): void {
  try {
    window.localStorage.setItem(DISABLED_PROVIDERS_KEY, JSON.stringify(Array.from(ids)));
  } catch {
    // Ignore localStorage quota errors.
  }
}

// Strip ephemeral in-flight deliveryState/streaming flags AND bulky multi-megabyte tool payloads / base64 attachments
// from cold-start boot cache snapshots so localStorage serialization stays <20 KB (<1ms on UI thread) and a crashed
// Sending turn can NEVER survive an app restart as a zombie Sending bubble (Go hot_cache.json owns recovery).
function sanitizeCachedSession(s: SessionRecord, keepMessages: boolean): SessionRecord {
  const rawMsgs = keepMessages ? (s.messages ?? []).slice(-4) : [];
  const cleanedMsgs = rawMsgs
    .filter((m) => {
      if (m.deliveryState === "sending") return false;
      if (m.role === "assistant" && m.streaming && !m.content && !(m.blocks && m.blocks.length > 0)) {
        return false;
      }
      return true;
    })
    .map((m) => ({
      ...m,
      streaming: false,
      steeringPending: false,
      content: m.content && m.content.length > 4000 ? `${m.content.slice(0, 4000)}…` : m.content,
      thoughtTrace: undefined,
      activitySteps: m.activitySteps?.slice(0, 12).map((st) => ({
        ...st,
        text: undefined,
        input: undefined,
        output: undefined,
      })),
      blocks: m.blocks?.slice(-6).map((blk) =>
        blk.kind === "text"
          ? {
              ...blk,
              content:
                blk.content.length > 4000 ? `${blk.content.slice(0, 4000)}…` : blk.content,
            }
          : {
              ...blk,
              steps: blk.steps.slice(0, 12).map((st) => ({
                ...st,
                text: undefined,
                input: undefined,
                output: undefined,
              })),
            },
      ),
      attachments: m.attachments?.map((att) => ({
        name: att.name,
        mimeType: att.mimeType,
        sizeLabel: att.sizeLabel,
      })),
    }));
  return {
    ...s,
    runState: "idle" as const,
    messages: cleanedMsgs,
  };
}

export function loadLiveBootCache(): LiveBootCache | null {
  try {
    const raw = window.localStorage.getItem(LIVE_BOOT_CACHE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as LiveBootCache;
    if (!parsed || typeof parsed !== "object") return null;
    if (Array.isArray(parsed.sessions)) {
      parsed.sessions = parsed.sessions.map((s) =>
        sanitizeCachedSession(s, s.id === parsed.activeSessionId),
      );
    }
    return parsed;
  } catch {
    return null;
  }
}

export function saveLiveBootCache(snap: LiveBootCache): void {
  try {
    const lastId =
      snap.lastActiveSessionId && snap.lastActiveSessionId !== "draft-session"
        ? snap.lastActiveSessionId
        : snap.activeSessionId && snap.activeSessionId !== "draft-session"
          ? snap.activeSessionId
          : "";
    const trimmedSessions = (snap.sessions ?? [])
      .filter((s) => s.id !== "draft-session")
      .slice(0, 20)
      .map((s) => sanitizeCachedSession(s, Boolean(lastId) && s.id === lastId));
    window.localStorage.setItem(
      LIVE_BOOT_CACHE_KEY,
      JSON.stringify({
        settings: snap.settings,
        providers: snap.providers,
        sessions: trimmedSessions,
        startupBehavior: snap.startupBehavior === "restore-last" ? "restore-last" : "blank-new",
        lastActiveSessionId: lastId,
        defaultModel: snap.defaultModel || "",
        defaultEffort: snap.defaultEffort || "",
        defaultPermission: snap.defaultPermission,
        modelEfforts: snap.modelEfforts,
        disabledModelEfforts: snap.disabledModelEfforts,
        defaultAgentName: snap.defaultAgentName || "",
        defaultAgentAvatar: snap.defaultAgentAvatar || "",
        openTabIds: lastId ? [lastId] : [],
        activeSessionId: lastId,
      }),
    );
  } catch {
    // Ignore localStorage quota errors.
  }
}

