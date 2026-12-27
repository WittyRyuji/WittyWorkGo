// Turn execution controller: live Send, Steer, Queue auto-drain, Stop, Diff approval, and SpecialCard (Permission/Asking/Retry) resolution.
import {
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
  useEffect,
  useRef,
  useState,
} from "react";
import { desktopApi } from "../../bridge/client";
import {
  applyCancelUnsentSteers,
  canonicalizeModelId,
  clearLiveTurnTelemetry,
  clearSessionUserStopped,
  evaluateFusionReadiness,
  getModelAvailability,
  parseGoalCommand,
} from "../../bridge/mappers";
import type {
  AgentSeat,
  ChatAttachment,
  ChatMessage,
  ComposerContextChip,
  InterfaceSettings,
  ProviderSummary,
  RuntimePreferences,
  SessionRecord,
  WorkspaceFile,
} from "../../bridge/types";

export interface OversizeTurnPrompt {
  sid: string;
  isSteer: boolean;
  isRetry?: boolean;
  oversizeReason?: "tokens" | "bytes";
  estimatedTokens: number;
  limitTokens: number;
  estimatedBytes?: number;
  limitBytes?: number;
  largestAttachment?: string;
  largestTokens?: number;
  onEdit: () => void;
  onSendAnyway: () => void;
}

export interface UseTurnExecutionParams {
  liveBackend: boolean;
  settings: InterfaceSettings;
  prefs: RuntimePreferences;
  agents: AgentSeat[];
  sessions: SessionRecord[];
  activeSession: SessionRecord;
  activeFile: WorkspaceFile | null;
  settingsRef: MutableRefObject<InterfaceSettings>;
  prefsRef: MutableRefObject<RuntimePreferences>;
  providersRef: MutableRefObject<ProviderSummary[]>;
  activeWorkspaceIdRef: MutableRefObject<string>;
  sessionsRef: MutableRefObject<SessionRecord[]>;
  liveSessionIdsRef: MutableRefObject<Set<string>>;
  sessionOpenSeqRef: MutableRefObject<Map<string, number>>;
  previewTimersRef: MutableRefObject<Map<string, { timeout?: number; interval?: number }>>;
  userStoppedRef: MutableRefObject<Set<string>>;
  setSessions: Dispatch<SetStateAction<SessionRecord[]>>;
  setOpenTabIds: Dispatch<SetStateAction<string[]>>;
  setActiveSessionId: Dispatch<SetStateAction<string>>;
  setSessionRightModules: Dispatch<SetStateAction<Record<string, import("../../bridge/types").RightPaneModule[]>>>;
  setSessionRightActiveTab: Dispatch<SetStateAction<Record<string, string>>>;
  rememberLastSession: (sid: string) => void;
  onReturnSteersToDraft?: (sid: string, returned: ChatMessage[]) => void;
  onPromptNotices?: (notices: string[]) => void;
}

export function useTurnExecution({
  liveBackend,
  agents,
  sessions,
  activeSession,
  activeFile,
  settingsRef,
  prefsRef,
  providersRef,
  activeWorkspaceIdRef,
  sessionsRef,
  liveSessionIdsRef,
  sessionOpenSeqRef,
  previewTimersRef,
  userStoppedRef,
  setSessions,
  setOpenTabIds,
  setActiveSessionId,
  setSessionRightModules,
  setSessionRightActiveTab,
  rememberLastSession,
  onReturnSteersToDraft,
  onPromptNotices,
}: UseTurnExecutionParams) {
  // P1-2: Serialize auto-drain of queued follow-up turns per session and cancel pending dispatch timers on Stop/unmount.
  const drainingQueueSidRef = useRef<Set<string>>(new Set());
  const queueTimersRef = useRef<Map<string, number>>(new Map());
  // P2-6b: Prevent rapid double-Enter on a blank draft from firing duplicate Session.Create RPCs.
  const creatingDraftRef = useRef<boolean>(false);
  const [oversizePrompt, setOversizePrompt] = useState<OversizeTurnPrompt | null>(null);
  const retrying = useRef(new Set<string>());
  const activeSid = useRef(activeSession.id);
  activeSid.current = activeSession.id;
  useEffect(() => {
    setOversizePrompt((p) => (p?.isRetry && p.sid !== activeSession.id ? null : p));
  }, [activeSession.id]);

  const clearQueueTimer = (sid: string) => {
    const tid = queueTimersRef.current.get(sid);
    if (tid !== undefined) {
      window.clearTimeout(tid);
      queueTimersRef.current.delete(sid);
    }
    drainingQueueSidRef.current.delete(sid);
  };

  useEffect(() => {
    return () => {
      for (const tid of queueTimersRef.current.values()) {
        window.clearTimeout(tid);
      }
      queueTimersRef.current.clear();
      drainingQueueSidRef.current.clear();
    };
  }, []);

  const clearPreviewTimer = (sid: string) => {
    const timers = previewTimersRef.current.get(sid);
    if (!timers) return;
    if (timers.timeout) window.clearTimeout(timers.timeout);
    if (timers.interval) window.clearInterval(timers.interval);
    previewTimersRef.current.delete(sid);
  };

  const handleResolveSpecialCard = (
    msgId: string,
    resolution: "approved" | "denied" | "revised" | "retried",
    optionId?: string,
    customAnswer?: string,
  ) => {
    const sess = activeSession;
    const targetMsg = sess.messages.find((m) => m.id === msgId);
    const card = targetMsg?.specialCard;

    if (resolution === "retried" && card?.kind === "error") {
      // Retry a failed /compact directly via Session.Compact instead of Session.Retry (which expects a failed HotCache turn).
      if (card.code === "ERR_COMPACT_FAILED" && liveBackend && liveSessionIdsRef.current.has(sess.id)) {
        setSessions((prev) =>
          prev.map((s) =>
            s.id === sess.id
              ? {
                  ...s,
                  runState: "idle",
                  messages: s.messages.filter((m) => m.id !== msgId),
                }
              : s,
          ),
        );
        handleSendMessage("/compact", undefined, undefined, sess.id);
        return;
      }
      const stripAttachments = optionId === "__retry_text_only__";
      const lastUserIdx = (() => {
        for (let i = sess.messages.length - 1; i >= 0; i--) {
          if (sess.messages[i].role === "user" && !sess.messages[i].steeringPending) return i;
        }
        return -1;
      })();
      const lastUser = lastUserIdx >= 0 ? sess.messages[lastUserIdx] : undefined;

      if (liveBackend && liveSessionIdsRef.current.has(sess.id)) {
        let retryModelId = sess.model;
        let retryEffort = sess.effort;
        if (sess.model === "Fusion") {
          const readiness = evaluateFusionReadiness(
            providersRef.current,
            {
              fusionMain: prefsRef.current.fusionMain,
              fusionWorkers: prefsRef.current.fusionWorkers,
              fusionLights: prefsRef.current.fusionLights,
              hiddenModels: prefsRef.current.hiddenModels,
            },
            settingsRef.current.language,
          );
          retryModelId = readiness.effectiveMainModel || "";
          retryEffort = readiness.effectiveMainEffort || sess.effort;
        } else {
          retryModelId = canonicalizeModelId(providersRef.current, retryModelId);
        }
        // Keep the failed turn intact until SESSION_TURN_START, even if events beat the RPC reply.
        const options = {
          sid: sess.id,
          stripAttachments,
          modelId: retryModelId || undefined,
          sessionModelId: sess.model === "Fusion" ? "Fusion" : undefined,
          effort: retryEffort,
          permissionMode: sess.permissionMode,
          compactAuto: prefsRef.current.compactAuto,
          compactAt: prefsRef.current.compactAt,
          maxImageSide: prefsRef.current.maxImageSide ?? 2048,
        };
        const isPending = () => {
          const current = sessionsRef.current.find((s) => s.id === sess.id);
          return current?.messages.some(
            (m) => m.id === msgId && m.specialCard?.kind === "error" && m.specialCard.pendingTurn !== false,
          );
        };
        const submitRetry = async (retryVersion?: string) => {
          if (retrying.current.has(sess.id) || !isPending()) return;
          retrying.current.add(sess.id);
          try {
            const ack = await desktopApi.session.retry({
              ...options,
              forceSend: Boolean(retryVersion),
              retryVersion,
            });
            if (ack?.needsOversizeConfirm && ack.retryVersion && activeSid.current === sess.id && isPending()) {
              let closed = false;
              const close = (send: boolean) => {
                if (closed) return;
                closed = true;
                setOversizePrompt(null);
                if (send && activeSid.current === sess.id) void submitRetry(ack.retryVersion);
              };
              setOversizePrompt({
                sid: sess.id,
                isSteer: false,
                isRetry: true,
                oversizeReason: ack.oversizeReason,
                estimatedTokens: ack.estimatedTokens ?? 0,
                limitTokens: ack.limitTokens ?? 0,
                estimatedBytes: ack.estimatedBytes,
                limitBytes: ack.limitBytes,
                largestAttachment: ack.largestAttachment,
                largestTokens: ack.largestTokens,
                onEdit: () => close(false),
                onSendAnyway: () => close(true),
              });
            } else if (ack?.accepted) {
              userStoppedRef.current.delete(sess.id);
              clearSessionUserStopped(sess.id);
              sessionOpenSeqRef.current.set(sess.id, (sessionOpenSeqRef.current.get(sess.id) ?? 0) + 1);
            }
          } catch (err) {
            const body = err instanceof Error ? err.message : String(err);
            setSessions((prev) => prev.map((s) => s.id !== sess.id ? s : {
              ...s,
              messages: s.messages.map((m) =>
                m.id === msgId && m.specialCard?.kind === "error" && m.specialCard.pendingTurn !== false
                  ? { ...m, specialCard: { ...m.specialCard, code: "ERR_RETRY_FAILED", body } }
                  : m,
              ),
            }));
          } finally {
            retrying.current.delete(sess.id);
          }
        };
        void submitRetry();
        return;
      }

      setSessions((prev) =>
        prev.map((s) =>
          s.id === sess.id
            ? {
                ...s,
                messages: s.messages.map((m) =>
                  m.id === msgId && m.specialCard
                    ? { ...m, specialCard: { ...m.specialCard, resolved: "retried" } }
                    : m,
                ),
              }
            : s,
        ),
      );
      if (lastUser) {
        handleSendMessage(
          lastUser.content,
          stripAttachments ? undefined : lastUser.attachments,
          lastUser.contextChips,
          sess.id,
        );
      }
      return;
    }

    const callId = card?.callId;
    if (liveBackend && callId && liveSessionIdsRef.current.has(sess.id)) {
      let wireAction = "deny";
      let wireOptionId = optionId ?? "";
      let wireScope: "once" | "session" | "all_projects" | undefined;

      if (card?.kind === "asking") {
        wireAction = resolution === "denied" ? "cancel" : "answer";
      } else if (card?.kind === "permission") {
        if (wireOptionId === "__allow_once__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "once";
        } else if (wireOptionId === "__allow_session__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "session";
        } else if (wireOptionId === "__allow_all_projects__") {
          wireAction = "approve";
          wireOptionId = "";
          wireScope = "all_projects";
        } else if (wireOptionId === "__allow_always__") {
          wireAction = "approve_always";
          wireOptionId = "";
        } else if (wireOptionId === "__deny__") {
          wireAction = "deny";
          wireOptionId = "";
        } else {
          const optMeta = card.options?.find((o) => o.id === wireOptionId);
          const sig = `${optMeta?.hint || ""} ${wireOptionId} ${optMeta?.label || ""}`.toLowerCase();
          if (resolution === "denied" || /reject|deny|cancel/.test(sig)) {
            wireAction = "deny";
          } else if (/always/.test(sig)) {
            wireAction = "approve_always";
          } else {
            wireAction = "approve";
          }
        }
      } else {
        wireAction = resolution === "approved" ? "approve" : "deny";
      }

      void desktopApi.session
        .resolveInteraction({
          sid: sess.id,
          callId,
          action: wireAction,
          optionId: wireOptionId,
          scope: wireScope,
          answers: customAnswer ? { answer: customAnswer } : undefined,
        })
        .catch(() => {});
    }

    setSessions((prev) =>
      prev.map((s) => {
        if (s.id !== sess.id) return s;
        const updatedMsgs = s.messages.map((m) =>
          m.id === msgId && m.specialCard
            ? {
                ...m,
                specialCard: {
                  ...m.specialCard,
                  resolved: resolution,
                  selectedOptionId: optionId ?? m.specialCard.selectedOptionId,
                },
              }
            : m,
        );
        const replyMsg: ChatMessage | null = customAnswer
          ? {
              id: `u-ask-${Date.now()}`,
              role: "user",
              authorName: "You",
              timestamp: new Date().toTimeString().slice(0, 5),
              content: customAnswer,
            }
          : null;
        const shouldResumeWorking =
          resolution === "approved" ||
          (card?.kind === "permission" && resolution === "denied");
        return {
          ...s,
          runState: shouldResumeWorking ? "working" : s.runState,
          messages: replyMsg ? [...updatedMsgs, replyMsg] : updatedMsgs,
        };
      }),
    );
  };

  const handleStopTurn = (sid: string, markUserStopped = true) => {
    if (markUserStopped) {
      userStoppedRef.current.add(sid);
    }
    clearLiveTurnTelemetry(sid, markUserStopped);
    clearQueueTimer(sid);
    clearPreviewTimer(sid);

    const targetSess = sessionsRef.current.find((s) => s.id === sid);
    const pendingSteerIds = (targetSess?.messages ?? [])
      .filter((m) => m.role === "user" && Boolean(m.steeringPending))
      .map((m) => m.id);

    // Settle currently streaming bubbles and non-steeringPending sending bubbles;
    // keep steeringPending bubbles intact until backend Cancel reports exactly which IDs had not started.
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              runState: "idle",
              activeGoal: null,
              messages: s.messages.map((m) => {
                if (m.streaming) {
                  return { ...m, streaming: false, deliveryState: "delivered" as const };
                }
                if (m.role === "user" && m.deliveryState === "sending" && !m.steeringPending) {
                  return {
                    ...m,
                    deliveryState: "failed" as const,
                    goalState: m.goalMode ? ("failed" as const) : m.goalState,
                  };
                }
                if (m.role === "user" && !m.steeringPending && m.goalMode && m.goalState === "active") {
                  return { ...m, goalState: "failed" as const };
                }
                return m;
              }),
            }
          : s,
      ),
    );

    const applyReturnedIds = (unsentIds: string[]) => {
      if (unsentIds.length === 0) return;
      const curSess = sessionsRef.current.find((s) => s.id === sid);
      if (!curSess) return;
      const { returned } = applyCancelUnsentSteers(curSess.messages, unsentIds);
      if (returned.length === 0) return;
      setSessions((prev) =>
        prev.map((s) => {
          if (s.id !== sid) return s;
          const res = applyCancelUnsentSteers(s.messages, unsentIds);
          return { ...s, messages: res.nextMessages };
        }),
      );
      onReturnSteersToDraft?.(sid, returned);
    };

    if (liveBackend && liveSessionIdsRef.current.has(sid)) {
      void desktopApi.session
        .cancel(sid, pendingSteerIds)
        .then((res) => {
          applyReturnedIds(Array.isArray(res?.unsentSteerIds) ? res.unsentSteerIds : []);
        })
        .catch(() => {
          // If Cancel RPC fails, never drop pending steer bubbles silently: keep them visible and mark failed.
          if (pendingSteerIds.length === 0) return;
          const idSet = new Set(pendingSteerIds);
          setSessions((prev) =>
            prev.map((s) =>
              s.id === sid
                ? {
                    ...s,
                    messages: s.messages.map((m) =>
                      m.role === "user" && idSet.has(m.id)
                        ? {
                            ...m,
                            deliveryState: "failed" as const,
                            steeringPending: false,
                            goalState: m.goalMode ? ("failed" as const) : m.goalState,
                          }
                        : m,
                    ),
                  }
                : s,
            ),
          );
        });
    } else if (pendingSteerIds.length > 0) {
      applyReturnedIds(pendingSteerIds);
    }
  };

  const handleQueueMessage = (
    sid: string,
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ) => {
    const now = new Date().toTimeString().slice(0, 5);
    const item = {
      id: `q-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      text,
      createdAt: now,
      attachments: attachments && attachments.length > 0 ? [...attachments] : undefined,
      contextChips: contextChips && contextChips.length > 0 ? [...contextChips] : undefined,
    };
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid ? { ...s, queuedMessages: [...(s.queuedMessages ?? []), item] } : s,
      ),
    );
  };

  const handleRemoveQueuedMessage = (sid: string, queueId: string) => {
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? { ...s, queuedMessages: (s.queuedMessages ?? []).filter((q) => q.id !== queueId) }
          : s,
      ),
    );
  };

  const handleSteerMessage = (
    sid: string,
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
  ): boolean => {
    // Never steer literal "/compact" into an in-flight turn; let the user run /compact once the turn settles.
    if (/^\/compact(?:\s+.*)?$/i.test(text.trim()) && (!attachments || attachments.length === 0)) {
      return false;
    }
    userStoppedRef.current.delete(sid);
    clearSessionUserStopped(sid);
    clearPreviewTimer(sid);
    if (!liveBackend || !liveSessionIdsRef.current.has(sid)) {
      setSessions((prev) =>
        prev.map((s) =>
          s.id === sid
            ? {
                ...s,
                runState: "idle",
                messages: s.messages.map((m) =>
                  m.streaming ? { ...m, streaming: false, deliveryState: "delivered" as const } : m,
                ),
              }
            : s,
        ),
      );
      return handleSendMessage(text, attachments, contextChips, sid);
    }

    const target = sessionsRef.current.find((s) => s.id === sid) ?? activeSession;
    let dispatchModelId = target.model;
    let dispatchEffort = target.effort;
    if (target.model === "Fusion") {
      const readiness = evaluateFusionReadiness(
        providersRef.current,
        {
          fusionMain: prefsRef.current.fusionMain,
          fusionWorkers: prefsRef.current.fusionWorkers,
          fusionLights: prefsRef.current.fusionLights,
          hiddenModels: prefsRef.current.hiddenModels,
        },
        settingsRef.current.language,
      );
      if (!readiness.ready || !readiness.effectiveMainModel) {
        return false;
      }
      dispatchModelId = readiness.effectiveMainModel;
      dispatchEffort = readiness.effectiveMainEffort || target.effort;
    } else {
      const avail = getModelAvailability(
        providersRef.current,
        target.model,
        prefsRef.current.hiddenModels,
        settingsRef.current.language,
      );
      if (!avail.available) {
        return false;
      }
      dispatchModelId = canonicalizeModelId(providersRef.current, dispatchModelId);
    }

    const cleanChips = contextChips && contextChips.length > 0 ? contextChips : undefined;
    const now = new Date().toTimeString().slice(0, 5);
    const goalParsed = parseGoalCommand(text);
    const displayUserText = goalParsed.isGoal ? goalParsed.goalText || text : text;
    const nextGoalPatch =
      goalParsed.isGoal && goalParsed.goalText
        ? { activeGoal: { text: goalParsed.goalText, updatedAt: now } }
        : {};
    const userMsgId = `u-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    const userMsg: ChatMessage = {
      id: userMsgId,
      role: "user",
      authorName: "You",
      timestamp: now,
      deliveryState: "sending",
      steeringPending: true,
      backendConfirmed: false,
      goalMode: goalParsed.isGoal || undefined,
      goalState: goalParsed.isGoal ? "active" : undefined,
      content: displayUserText,
      attachments,
      contextChips: cleanChips,
    };

    const proj =
      (target.projectId
        ? prefsRef.current.projects.find((p) => p.id === target.projectId)
        : undefined) ??
      (target.project
        ? prefsRef.current.projects.find((p) => p.name === target.project)
        : undefined);

    sessionOpenSeqRef.current.set(sid, (sessionOpenSeqRef.current.get(sid) ?? 0) + 1);
    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              ...nextGoalPatch,
              updatedAgo: "now",
              messages: [...s.messages, userMsg],
            }
          : s,
      ),
    );

    const wireAttachments =
      attachments && attachments.length > 0
        ? attachments.map((a) => ({
            name: a.name,
            mimeType: a.mimeType,
            sizeLabel: a.sizeLabel,
            sourcePath: a.sourcePath,
            rawBase64: a.rawBase64,
            origBytes: a.origBytes,
            sha256: a.sha256,
            dataUrl: a.dataUrl,
            frames: a.frames,
            textContent: a.textContent,
            partial: a.partial,
            partialReason: a.partialReason,
          }))
        : undefined;
    const wireChips = cleanChips?.map((c) => ({
      kind: c.kind,
      filePath: c.filePath,
      startLine: c.startLine,
      endLine: c.endLine,
      lang: c.lang,
      snippet: c.snippet,
    }));

    const revokeAttachmentBlobs = () => {
      if (attachments?.length) {
        for (const att of attachments) {
          if (att.previewUrl?.startsWith("blob:")) {
            try {
              URL.revokeObjectURL(att.previewUrl);
            } catch {
              // ignore
            }
          }
        }
      }
    };

    const dispatchSteer = (forceSend = false) => {
      void desktopApi.session
        .steer({
          sid,
          text,
          clientMessageId: userMsgId,
          attachments: wireAttachments,
          contextChips: wireChips,
          workingDir: proj?.path ?? "",
          modelId: dispatchModelId,
          sessionModelId: target.model === "Fusion" ? "Fusion" : undefined,
          effort: dispatchEffort.toLowerCase(),
          permissionMode: target.permissionMode,
          maxImageSide: prefsRef.current.maxImageSide ?? 2048,
          compactAuto: prefsRef.current.compactAuto,
          compactAt: prefsRef.current.compactAt,
          forceSend: forceSend || undefined,
        })
        .then((ack) => {
          if (ack?.cancelled) {
            revokeAttachmentBlobs();
            return;
          }
          if (ack?.promptNotices && ack.promptNotices.length > 0) {
            onPromptNotices?.(ack.promptNotices);
          }
          if (ack?.needsOversizeConfirm) {
            setSessions((prev) =>
              prev.map((s) =>
                s.id === sid
                  ? { ...s, messages: s.messages.filter((m) => m.id !== userMsgId) }
                  : s,
              ),
            );
            setOversizePrompt({
              sid,
              isSteer: true,
              oversizeReason: ack.oversizeReason,
              estimatedTokens: ack.estimatedTokens ?? 0,
              limitTokens: ack.limitTokens ?? 0,
              estimatedBytes: ack.estimatedBytes,
              limitBytes: ack.limitBytes,
              largestAttachment: ack.largestAttachment,
              largestTokens: ack.largestTokens,
              onEdit: () => {
                setOversizePrompt(null);
                onReturnSteersToDraft?.(sid, [userMsg]);
              },
              onSendAnyway: () => {
                setOversizePrompt(null);
                setSessions((prev) =>
                  prev.map((s) =>
                    s.id === sid
                      ? { ...s, updatedAgo: "now", messages: [...s.messages, userMsg] }
                      : s,
                  ),
                );
                dispatchSteer(true);
              },
            });
            return;
          }
          if (!ack?.accepted) {
            throw new Error("Backend did not confirm steer delivery.");
          }
          revokeAttachmentBlobs();
        })
        .catch((err) => {
          const msgText = err instanceof Error ? err.message : String(err);
          const curSess = sessionsRef.current.find((s) => s.id === sid);
          const stillWorking = curSess?.runState === "working";
          setSessions((prev) =>
            prev.map((s) => {
              if (s.id !== sid) return s;
              const withoutRejected = s.messages.filter((m) => m.id !== userMsgId);
              if (stillWorking) {
                // Keep active turn running untouched (R3): return rejected steer to draft and surface error once.
                return { ...s, messages: withoutRejected };
              }
              return {
                ...s,
                runState: "error",
                messages: [
                  ...withoutRejected,
                  {
                    id: `err-steer-${Date.now()}`,
                    role: "assistant",
                    authorName: agents[0]?.name || "Iris",
                    modelName: s.model,
                    avatarUrl: agents[0].pack.avatarUrl,
                    timestamp: new Date().toTimeString().slice(0, 5),
                    deliveryState: "failed",
                    failed: true,
                    content: "",
                    specialCard: {
                      kind: "error",
                      code: "ERR_STEER_FAILED",
                      title: "Could Not Steer Turn",
                      body: msgText,
                    },
                  },
                ],
              };
            }),
          );
          onReturnSteersToDraft?.(sid, [userMsg]);
          if (stillWorking) {
            onPromptNotices?.([msgText]);
          }
        });
    };
    dispatchSteer(false);
    return true;
  };

  const handleSendQueuedNow = (sid: string, queueId: string) => {
    const targetSess = sessionsRef.current.find((s) => s.id === sid);
    const item = targetSess?.queuedMessages?.find((q) => q.id === queueId);
    if (!item) return;
    const accepted = handleSteerMessage(sid, item.text, item.attachments, item.contextChips);
    if (accepted) {
      handleRemoveQueuedMessage(sid, queueId);
    }
  };

  const handleSendMessage = (
    text: string,
    attachments?: ChatAttachment[],
    contextChips?: ComposerContextChip[],
    targetSessionId?: string,
  ): boolean => {
    const targetSess =
      (targetSessionId ? sessionsRef.current.find((s) => s.id === targetSessionId) : undefined) ??
      activeSession;
    userStoppedRef.current.delete(targetSess.id);
    clearSessionUserStopped(targetSess.id);
    clearPreviewTimer(targetSess.id);

    const cleanChips = contextChips && contextChips.length > 0 ? contextChips : undefined;
    const contextHeader = cleanChips
      ? cleanChips
          .map((c) => {
            const range =
              c.startLine <= 0
                ? ""
                : c.startLine === c.endLine
                  ? `#L${c.startLine}`
                  : `#L${c.startLine}-L${c.endLine}`;
            return c.snippet
              ? `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]\n\`\`\`${c.lang}\n${c.snippet}\n\`\`\``
              : `[${c.kind === "ask" ? "Ask" : "Ref"} ${c.filePath}${range}]`;
          })
          .join("\n\n")
      : "";
    const wireText = contextHeader ? `${contextHeader}\n\n${text}` : text;

    const now = new Date().toTimeString().slice(0, 5);
    const promptTokEst = Math.max(
      24,
      Math.round(wireText.length * 0.45) + (attachments?.length ?? 0) * 180,
    );
    const goalParsed = parseGoalCommand(text);
    const displayUserText = goalParsed.isGoal ? goalParsed.goalText || text : text;
    const nextGoalPatch =
      goalParsed.isGoal && goalParsed.goalText
        ? { activeGoal: { text: goalParsed.goalText, updatedAt: now } }
        : {};

    const userMsgId = `u-${Date.now()}`;
    const userMsg: ChatMessage = {
      id: userMsgId,
      role: "user",
      authorName: "You",
      timestamp: now,
      deliveryState: liveBackend ? "sending" : "delivered",
      backendConfirmed: !liveBackend,
      goalMode: goalParsed.isGoal || undefined,
      goalState: goalParsed.isGoal ? "active" : undefined,
      content: displayUserText,
      attachments,
      contextChips: cleanChips,
    };

    // Live Go backend path: enforce availability / Fusion same-tier failover guard BEFORE dispatching any turn.
    if (liveBackend) {
      const target = targetSess;
      let dispatchModelId = target.model;
      let dispatchEffort = target.effort;
      if (target.model === "Fusion") {
        const readiness = evaluateFusionReadiness(
          providersRef.current,
          {
            fusionMain: prefsRef.current.fusionMain,
            fusionWorkers: prefsRef.current.fusionWorkers,
            fusionLights: prefsRef.current.fusionLights,
            hiddenModels: prefsRef.current.hiddenModels,
          },
          settingsRef.current.language,
        );
        if (!readiness.ready || !readiness.effectiveMainModel) {
          drainingQueueSidRef.current.delete(target.id);
          return false;
        }
        dispatchModelId = readiness.effectiveMainModel;
        dispatchEffort = readiness.effectiveMainEffort || target.effort;
      } else {
        const avail = getModelAvailability(
          providersRef.current,
          target.model,
          prefsRef.current.hiddenModels,
          settingsRef.current.language,
        );
        if (!avail.available) {
          drainingQueueSidRef.current.delete(target.id);
          return false;
        }
        // Always upgrade any legacy unprefixed BYOK model ID (e.g. bare "gemini-4-hydrogen")
        // to its canonical backend-prefixed wire ID ("api:<providerId>:<customID>") before Go Switcher routing.
        dispatchModelId = canonicalizeModelId(providersRef.current, dispatchModelId);
      }

      // Intercept explicit /compact command and route directly to backend Session.Compact RPC
      // instead of sending literal "/compact" as a normal prompt turn.
      if (/^\/compact(?:\s+.*)?$/i.test(text.trim()) && (!attachments || attachments.length === 0)) {
        const sid = target.id;
        if (!liveSessionIdsRef.current.has(sid)) {
          return true;
        }
        if (target.runState === "working" || target.runState === "asking") {
          drainingQueueSidRef.current.delete(sid);
          return false;
        }
        sessionOpenSeqRef.current.set(sid, (sessionOpenSeqRef.current.get(sid) ?? 0) + 1);
        const isZh = settingsRef.current.language === "zh-CN";
        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  runState: "working",
                  updatedAgo: "now",
                  messages: [
                    ...s.messages,
                    { ...userMsg, deliveryState: "delivered", backendConfirmed: true },
                  ],
                }
              : s,
          ),
        );
        void (async () => {
          try {
            const res = await desktopApi.session.compact({
              sid,
              modelId: dispatchModelId,
              effort: dispatchEffort.toLowerCase(),
            });
            const win = target.contextWindowTokens > 0 ? target.contextWindowTokens : 128000;
            const after = Math.max(0, res.tokensAfter ?? 0);
            const pct = Math.min(100, Math.max(0, Math.round((after / win) * 100)));
            const summaryText = res.compacted
              ? isZh
                ? `已完成上下文压缩：**${(res.tokensBefore ?? 0).toLocaleString()} → ${after.toLocaleString()} tokens**（活跃消息 ${res.activeMessages} 条）。完整原始记录保留在本地分片，已重置旧远端会话，下一轮将从精简上下文轻装续聊。`
                : `Context compacted: **${(res.tokensBefore ?? 0).toLocaleString()} → ${after.toLocaleString()} tokens** (${res.activeMessages} active message(s)). Full verbatim history remains archived in local shards, and any stale remote ACP session has been reset.`
              : isZh
                ? `当前活跃上下文已很精简（约 **${after.toLocaleString()} tokens**），已清理旧远端会话映射，无需进一步压缩。`
                : `Active context is already compact (~**${after.toLocaleString()} tokens**); remote session binding has been reset cleanly.`;
            setSessions((prev) =>
              prev.map((s) =>
                s.id === sid
                  ? {
                      ...s,
                      runState: "done",
                      contextUsedTokens: after,
                      contextPercent: pct,
                      contextTokensLabel: `${pct}% · ${Math.round(after / 1000)}K/${Math.round(win / 1000)}K`,
                      messages: [
                        ...s.messages,
                        {
                          id: `compact-${Date.now()}`,
                          role: "assistant",
                          authorName: agents[0]?.name || "Iris",
                          modelName: s.model,
                          avatarUrl: agents[0]?.pack.avatarUrl || "./image/iris_closeup.png",
                          timestamp: new Date().toTimeString().slice(0, 5),
                          deliveryState: "delivered",
                          backendConfirmed: true,
                          content: summaryText,
                        },
                      ],
                    }
                  : s,
              ),
            );
          } catch (err) {
            const msgText = err instanceof Error ? err.message : String(err);
            setSessions((prev) =>
              prev.map((s) =>
                s.id === sid
                  ? {
                      ...s,
                      runState: "error",
                      messages: [
                        ...s.messages,
                        {
                          id: `err-compact-${Date.now()}`,
                          role: "assistant",
                          authorName: agents[0]?.name || "Iris",
                          modelName: s.model,
                          avatarUrl: agents[0]?.pack.avatarUrl || "./image/iris_closeup.png",
                          timestamp: new Date().toTimeString().slice(0, 5),
                          deliveryState: "failed",
                          failed: true,
                          content: "",
                          specialCard: {
                            kind: "error",
                            code: "ERR_COMPACT_FAILED",
                            title: isZh ? "上下文压缩失败" : "Context Compaction Failed",
                            body: msgText,
                          },
                        },
                      ],
                    }
                  : s,
              ),
            );
          }
        })();
        return true;
      }

      // Prevent rapid double-send from silently dropping the 2nd message while Session.Create is in flight.
      if (!liveSessionIdsRef.current.has(target.id) && creatingDraftRef.current) {
        return false;
      }

      const proj =
        (target.projectId
          ? prefsRef.current.projects.find((p) => p.id === target.projectId)
          : undefined) ??
        (target.project
          ? prefsRef.current.projects.find((p) => p.name === target.project)
          : undefined);
      const runLiveSend = async () => {
        let sid = target.id;
        if (!liveSessionIdsRef.current.has(sid)) {
          if (creatingDraftRef.current) {
            drainingQueueSidRef.current.delete(target.id);
            return;
          }
          creatingDraftRef.current = true;
          try {
            const isPlaceholder =
              !target.title.trim() ||
              /^(new session|new conversation|untitled session|untitled|新对话|新建会话)$/i.test(
                target.title.trim(),
              );
            const detail = await desktopApi.session.create({
              title: isPlaceholder ? "" : target.title,
              workspaceId: activeWorkspaceIdRef.current || "",
              projectId: proj?.id ?? "",
              modelId: target.model === "Fusion" ? "Fusion" : dispatchModelId,
              effort: dispatchEffort.toLowerCase(),
              permissionMode: target.permissionMode,
            });
            sid = detail.catalog.id;
            liveSessionIdsRef.current.add(sid);
            setSessions((prev) =>
              prev.map((s) =>
                s.id === target.id
                  ? {
                      ...s,
                      id: sid,
                      project: proj?.name || s.project,
                      projectId: proj?.id || s.projectId,
                      title: detail.catalog.title?.trim() || s.title,
                    }
                  : s,
              ),
            );
            setOpenTabIds((prev) => {
              const cleaned = prev.filter((tid) => tid !== target.id && tid !== "draft-session");
              return cleaned.includes(sid) ? cleaned : [...cleaned, sid];
            });
            // Carry over any right-panel browser/file modules opened while drafting this conversation
            if (target.id === "draft-session") {
              setSessionRightModules((prev) => {
                const draftMods = prev["draft-session"];
                if (!draftMods || draftMods.length === 0) return prev;
                const next = { ...prev, [sid]: draftMods };
                delete next["draft-session"];
                return next;
              });
              setSessionRightActiveTab((prev) => {
                const draftTab = prev["draft-session"];
                if (!draftTab) return prev;
                const next = { ...prev, [sid]: draftTab };
                delete next["draft-session"];
                return next;
              });
            }
            setActiveSessionId(sid);
            rememberLastSession(sid);
          } catch (createErr) {
            drainingQueueSidRef.current.delete(target.id);
            const msgText = createErr instanceof Error ? createErr.message : String(createErr);
            setSessions((prev) =>
              prev.map((s) =>
                s.id === target.id
                  ? {
                      ...s,
                      runState: "error",
                      messages: [
                        ...s.messages,
                        { ...userMsg, deliveryState: "failed" as const },
                        {
                          id: `err-create-${Date.now()}`,
                          role: "assistant",
                          authorName: agents[0]?.name || "Iris",
                          modelName: s.model,
                          avatarUrl: agents[0].pack.avatarUrl,
                          timestamp: new Date().toTimeString().slice(0, 5),
                          deliveryState: "failed",
                          failed: true,
                          content: "",
                          specialCard: {
                            kind: "error",
                            code: "ERR_SESSION_CREATE",
                            title: "Could Not Create Session",
                            body: msgText,
                          },
                        },
                      ],
                    }
                  : s,
              ),
            );
            return;
          } finally {
            creatingDraftRef.current = false;
          }
        }
        // Invalidate any older in-flight Session.Open RPC so it can never overwrite this new user turn.
        sessionOpenSeqRef.current.set(sid, (sessionOpenSeqRef.current.get(sid) ?? 0) + 1);
        // Append user message as "sending" first — DO NOT show Working until Go backend confirms delivery!
        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  ...nextGoalPatch,
                  updatedAgo: "now",
                  messages: [...s.messages, userMsg],
                }
              : s,
          ),
        );
        try {
          const wireAttachments =
            attachments && attachments.length > 0
              ? attachments.map((a) => ({
                  name: a.name,
                  mimeType: a.mimeType,
                  sizeLabel: a.sizeLabel,
                  sourcePath: a.sourcePath,
                  rawBase64: a.rawBase64,
                  origBytes: a.origBytes,
                  sha256: a.sha256,
                  dataUrl: a.dataUrl,
                  frames: a.frames,
                  textContent: a.textContent,
                  partial: a.partial,
                  partialReason: a.partialReason,
                }))
              : undefined;
          const wireChips = cleanChips?.map((c) => ({
            kind: c.kind,
            filePath: c.filePath,
            startLine: c.startLine,
            endLine: c.endLine,
            lang: c.lang,
            snippet: c.snippet,
          }));
          const sendPayload = {
            sid,
            text,
            clientMessageId: userMsgId,
            attachments: wireAttachments,
            contextChips: wireChips,
            workingDir: proj?.path ?? "",
            modelId: dispatchModelId,
            sessionModelId: target.model === "Fusion" ? "Fusion" : undefined,
            effort: dispatchEffort.toLowerCase(),
            permissionMode: target.permissionMode,
            maxImageSide: prefsRef.current.maxImageSide ?? 2048,
            compactAuto: prefsRef.current.compactAuto,
            compactAt: prefsRef.current.compactAt,
          };
          const ack = await desktopApi.session.send(sendPayload);
          if (ack?.promptNotices && ack.promptNotices.length > 0) {
            onPromptNotices?.(ack.promptNotices);
          }
          if (ack?.needsOversizeConfirm) {
            setSessions((prev) =>
              prev.map((s) =>
                s.id === sid
                  ? {
                      ...s,
                      activeGoal: goalParsed.isGoal ? null : s.activeGoal,
                      messages: s.messages.filter((m) => m.id !== userMsgId),
                    }
                  : s,
              ),
            );
            setOversizePrompt({
              sid,
              isSteer: false,
              oversizeReason: ack.oversizeReason,
              estimatedTokens: ack.estimatedTokens ?? 0,
              limitTokens: ack.limitTokens ?? 0,
              estimatedBytes: ack.estimatedBytes,
              limitBytes: ack.limitBytes,
              largestAttachment: ack.largestAttachment,
              largestTokens: ack.largestTokens,
              onEdit: () => {
                setOversizePrompt(null);
                onReturnSteersToDraft?.(sid, [userMsg]);
              },
              onSendAnyway: () => {
                setOversizePrompt(null);
                setSessions((prev) =>
                  prev.map((s) =>
                    s.id === sid
                      ? {
                          ...s,
                          ...nextGoalPatch,
                          updatedAgo: "now",
                          messages: [...s.messages, userMsg],
                        }
                      : s,
                  ),
                );
                void desktopApi.session
                  .send({ ...sendPayload, forceSend: true })
                  .then((forcedAck) => {
                    if (forcedAck?.promptNotices && forcedAck.promptNotices.length > 0) {
                      onPromptNotices?.(forcedAck.promptNotices);
                    }
                    if (!forcedAck?.accepted) {
                      throw new Error("Backend did not confirm delivery of this turn.");
                    }
                  })
                  .catch((forceErr) => {
                    const msgText = forceErr instanceof Error ? forceErr.message : String(forceErr);
                    setSessions((prev) =>
                      prev.map((s) =>
                        s.id === sid
                          ? {
                              ...s,
                              runState: "error",
                              activeGoal: null,
                              messages: [
                                ...s.messages.map((m) =>
                                  m.id === userMsgId
                                    ? { ...m, deliveryState: "failed" as const }
                                    : m,
                                ),
                                {
                                  id: `err-send-${Date.now()}`,
                                  role: "assistant",
                                  authorName: agents[0]?.name || "Iris",
                                  modelName: s.model,
                                  avatarUrl: agents[0].pack.avatarUrl,
                                  timestamp: new Date().toTimeString().slice(0, 5),
                                  deliveryState: "failed",
                                  failed: true,
                                  content: "",
                                  specialCard: {
                                    kind: "error",
                                    code: "ERR_SEND_FAILED",
                                    title: "Could Not Send Turn",
                                    body: msgText,
                                  },
                                },
                              ],
                            }
                          : s,
                      ),
                    );
                  });
              },
            });
            return;
          }
          if (!ack?.accepted) {
            throw new Error("Backend did not confirm delivery of this turn.");
          }
          // Wait for remote provider DataStarted (MODEL_STARTED) frame before marking delivered & entering Working.
        } catch (err) {
          const msgText = err instanceof Error ? err.message : String(err);
          setSessions((prev) =>
            prev.map((s) =>
              s.id === sid
                ? {
                    ...s,
                    runState: "error",
                    activeGoal: null,
                    messages: [
                      ...s.messages.map((m) =>
                        m.id === userMsgId
                          ? {
                              ...m,
                              deliveryState: "failed" as const,
                              goalState: m.goalMode ? ("failed" as const) : m.goalState,
                            }
                          : m,
                      ),
                      {
                        id: `err-send-${Date.now()}`,
                        role: "assistant",
                        authorName: agents[0]?.name || "Iris",
                        modelName: s.model,
                        avatarUrl: agents[0].pack.avatarUrl,
                        timestamp: new Date().toTimeString().slice(0, 5),
                        deliveryState: "failed",
                        failed: true,
                        content: "",
                        specialCard: {
                          kind: "error",
                          code: "ERR_SEND_FAILED",
                          title: "Could Not Send Turn",
                          body: msgText,
                        },
                      },
                    ],
                  }
                : s,
            ),
          );
        }
      };
      void runLiveSend();
      return true;
    }

    const sid = targetSess.id;
    const replyId = `a-${Date.now() + 1}`;
    const fullReply =
      settingsRef.current.workspaceMode === "pro" && activeFile
        ? `Checked \`${activeFile.path}\` in PRO context. Boundary invariants look clean; click **Diff** to inspect live edits or **Format** before saving.`
        : `Acknowledged in **${targetSess.model}** (\`${targetSess.effort}\` effort). Delegated verification from **Iris · Main** down the conducting light bars to **Go Coder** & **QA Runner**.`;

    const startWallMs = Date.now();
    const assistantMsg: ChatMessage = {
      id: replyId,
      role: "assistant",
      authorName: "Iris",
      modelName: targetSess.model,
      avatarUrl: agents[0].pack.avatarUrl,
      timestamp: now,
      deliveryState: "sending",
      backendConfirmed: true,
      thoughtStartedAt: startWallMs,
      thoughtTrace: [
        `Loaded context window (${targetSess.contextUsedTokens.toLocaleString()} / ${targetSess.contextWindowTokens.toLocaleString()} tokens)`,
        `Checked active workspace file ${activeFile?.path || "(none)"}`,
      ],
      content: "",
      tokens: 0,
      tps: 0,
      streaming: true,
    };

    const startTime = performance.now();
    const baseUsed = targetSess.contextUsedTokens + promptTokEst;

    setSessions((prev) =>
      prev.map((s) =>
        s.id === sid
          ? {
              ...s,
              ...nextGoalPatch,
              runState: "working",
              updatedAgo: "now",
              contextUsedTokens: baseUsed,
              contextPercent: Math.min(100, Math.max(1, Math.round((baseUsed / s.contextWindowTokens) * 100))),
              messages: [...s.messages, userMsg, assistantMsg],
            }
          : s,
      ),
    );

    let cursor = 0;
    const handleObj: { timeout?: number; interval?: number } = {};
    previewTimersRef.current.set(sid, handleObj);

    handleObj.timeout = window.setTimeout(() => {
      if (previewTimersRef.current.get(sid) !== handleObj) return;
      const thinkDoneMs = Math.max(250, Date.now() - startWallMs);
      handleObj.interval = window.setInterval(() => {
        if (previewTimersRef.current.get(sid) !== handleObj) {
          if (handleObj.interval) window.clearInterval(handleObj.interval);
          return;
        }
        cursor += 6;
        const done = cursor >= fullReply.length;
        const slice = fullReply.slice(0, cursor);
        const outTokens = Math.max(8, Math.round(slice.length * 0.65));
        const elapsedSec = Math.max(0.08, (performance.now() - startTime) / 1000);
        const liveTps = Number((outTokens / elapsedSec).toFixed(1));
        const totalUsed = baseUsed + outTokens;
        const doneClock = new Date().toTimeString().slice(0, 5);

        setSessions((prev) =>
          prev.map((s) =>
            s.id === sid
              ? {
                  ...s,
                  runState: done ? "done" : "working",
                  activeGoal: done ? null : s.activeGoal,
                  contextUsedTokens: totalUsed,
                  contextPercent: Math.min(100, Math.max(1, Math.round((totalUsed / s.contextWindowTokens) * 100))),
                  lastTps: liveTps,
                  usage: done
                    ? (() => {
                        const mockUsageModel =
                          s.model === "Fusion"
                            ? prefsRef.current.fusionMain?.model || "Gemini 4"
                            : s.model;
                        return {
                          ...s.usage,
                          input: s.usage.input + promptTokEst,
                          output: s.usage.output + outTokens,
                          byModel: {
                            ...s.usage.byModel,
                            [mockUsageModel]:
                              (s.usage.byModel[mockUsageModel] ?? 0) + promptTokEst + outTokens,
                          },
                          modelDetails: {
                            ...s.usage.modelDetails,
                            [mockUsageModel]: {
                              input: (s.usage.modelDetails[mockUsageModel]?.input ?? 0) + promptTokEst,
                              output: (s.usage.modelDetails[mockUsageModel]?.output ?? 0) + outTokens,
                              cacheWrite: s.usage.modelDetails[mockUsageModel]?.cacheWrite ?? null,
                              cacheRead: s.usage.modelDetails[mockUsageModel]?.cacheRead ?? 0,
                            },
                          },
                        };
                      })()
                    : s.usage,
                  speed: {
                    tokensPerSecond: liveTps,
                    outputTokens: outTokens,
                    modelSeconds: Number(elapsedSec.toFixed(1)),
                    firstTokenSeconds: Number((thinkDoneMs / 1000).toFixed(2)),
                    generationTokensPerSecond: Number((outTokens / Math.max(0.05, elapsedSec - 0.1)).toFixed(1)),
                  },
                  messages: s.messages.map((m) =>
                    m.id === replyId
                      ? {
                          ...m,
                          content: slice,
                          timestamp: done ? doneClock : m.timestamp,
                          deliveryState: done ? "delivered" : "sending",
                          thoughtDurationMs: m.thoughtDurationMs ?? thinkDoneMs,
                          tokens: outTokens,
                          tps: liveTps,
                          streaming: !done,
                        }
                      : done && m.id === userMsgId && m.goalMode
                        ? { ...m, goalState: "completed" }
                        : m,
                  ),
                }
              : s,
          ),
        );
        if (done) {
          clearPreviewTimer(sid);
        }
      }, 32);
    }, 650);
    return true;
  };

  // Auto-dispatch next queued follow-up message when a turn completes naturally (never fires after explicit Stop or concurrently)
  useEffect(() => {
    const doneSids = new Set(sessions.filter((s) => s.runState === "done").map((s) => s.id));
    for (const sid of Array.from(drainingQueueSidRef.current)) {
      if (!doneSids.has(sid) && !queueTimersRef.current.has(sid)) {
        drainingQueueSidRef.current.delete(sid);
      }
    }
    for (const s of sessions) {
      if (
        s.runState === "done" &&
        (s.queuedMessages?.length ?? 0) > 0 &&
        !userStoppedRef.current.has(s.id) &&
        !drainingQueueSidRef.current.has(s.id)
      ) {
        const sid = s.id;
        drainingQueueSidRef.current.add(sid);
        const tid = window.setTimeout(() => {
          queueTimersRef.current.delete(sid);
          if (userStoppedRef.current.has(sid)) {
            drainingQueueSidRef.current.delete(sid);
            return;
          }
          const liveSess = sessionsRef.current.find((item) => item.id === sid);
          if (!liveSess || liveSess.runState !== "done" || !(liveSess.queuedMessages?.length)) {
            drainingQueueSidRef.current.delete(sid);
            return;
          }
          const nextItem = liveSess.queuedMessages[0]!;
          const dispatched = handleSendMessage(
            nextItem.text,
            nextItem.attachments,
            nextItem.contextChips,
            sid,
          );
          if (dispatched) {
            setSessions((prev) =>
              prev.map((item) =>
                item.id === sid
                  ? {
                      ...item,
                      queuedMessages: (item.queuedMessages ?? []).filter(
                        (q) => q.id !== nextItem.id,
                      ),
                    }
                  : item,
              ),
            );
          }
        }, 60);
        queueTimersRef.current.set(sid, tid);
        break;
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessions]);

  const handleApproveDiff = (diffId: string) => {
    setSessions((prev) =>
      prev.map((s) => ({
        ...s,
        messages: s.messages.map((m) =>
          m.diff && m.diff.id === diffId
            ? { ...m, diff: { ...m.diff, approved: !m.diff.approved } }
            : m,
        ),
      })),
    );
  };
  return {
    clearPreviewTimer,
    handleResolveSpecialCard,
    handleStopTurn,
    handleQueueMessage,
    handleRemoveQueuedMessage,
    handleSteerMessage,
    handleSendQueuedNow,
    handleSendMessage,
    handleApproveDiff,
    oversizePrompt,
  };
}
