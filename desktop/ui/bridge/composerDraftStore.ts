// Per-session composer draft cache and pure helpers for returning unsent Steer messages to the composer on Stop (D2).
import type { ChatAttachment, ChatMessage, ComposerContextChip } from "./types";

export interface ComposerDraftEntry {
  draft: string;
  attachments: ChatAttachment[];
  contextChips: ComposerContextChip[];
}

const sessionDraftMap = new Map<string, ComposerDraftEntry>();

export function getSessionDraftEntry(sid: string): ComposerDraftEntry {
  const existing = sessionDraftMap.get(sid);
  if (!existing) {
    return { draft: "", attachments: [], contextChips: [] };
  }
  return {
    draft: existing.draft,
    attachments: [...existing.attachments],
    contextChips: [...existing.contextChips],
  };
}

export function setSessionDraftEntry(sid: string, entry: ComposerDraftEntry): void {
  if (!entry.draft && entry.attachments.length === 0 && entry.contextChips.length === 0) {
    sessionDraftMap.delete(sid);
    return;
  }
  sessionDraftMap.set(sid, {
    draft: entry.draft,
    attachments: [...entry.attachments],
    contextChips: [...entry.contextChips],
  });
}

export function clearSessionDraftEntry(sid: string): void {
  sessionDraftMap.delete(sid);
}

function sanitizeReturnedAttachment(att: ChatAttachment): ChatAttachment {
  // Steer revoked blob: previewUrl upon send; strip it so ChatComposer falls back to att.dataUrl cleanly.
  if (att.previewUrl && att.previewUrl.startsWith("blob:")) {
    const next: ChatAttachment = { ...att };
    delete next.previewUrl;
    return next;
  }
  return { ...att };
}

/**
 * Pure merge helper (D2): prepends unsent Steer bubbles in original FIFO order ahead of existing draft text,
 * preserving attachments (with revoked blob: previewUrl stripped) and contextChips, and restoring "/goal " prefix.
 */
export function mergeReturnedSteersIntoDraft(
  returnedMessages: ChatMessage[],
  existing: ComposerDraftEntry,
): ComposerDraftEntry {
  const textParts: string[] = [];
  const returnedAttachments: ChatAttachment[] = [];
  const returnedChips: ComposerContextChip[] = [];
  const seenChipIds = new Set<string>();

  for (const msg of returnedMessages) {
    let text = (msg.content ?? "").trim();
    if (msg.goalMode && text && !/^\/goal(?:\s|$)/i.test(text)) {
      text = `/goal ${text}`;
    } else if (msg.goalMode && !text) {
      text = "/goal ";
    }
    if (text) {
      textParts.push(text);
    }
    if (msg.attachments && msg.attachments.length > 0) {
      for (const att of msg.attachments) {
        returnedAttachments.push(sanitizeReturnedAttachment(att));
      }
    }
    if (msg.contextChips && msg.contextChips.length > 0) {
      for (const chip of msg.contextChips) {
        if (!seenChipIds.has(chip.id)) {
          seenChipIds.add(chip.id);
          returnedChips.push({ ...chip });
        }
      }
    }
  }

  const existingDraft = existing.draft ?? "";
  if (existingDraft.trim().length > 0) {
    textParts.push(existingDraft);
  }
  const mergedDraft = textParts.join("\n\n");

  const mergedAttachments = [...returnedAttachments, ...(existing.attachments ?? [])];
  const mergedChips = [...returnedChips];
  for (const chip of existing.contextChips ?? []) {
    if (!seenChipIds.has(chip.id)) {
      seenChipIds.add(chip.id);
      mergedChips.push(chip);
    }
  }

  return {
    draft: mergedDraft,
    attachments: mergedAttachments,
    contextChips: mergedChips,
  };
}

/**
 * Removes ONLY the message IDs explicitly reported as unsent by backend Cancel, returning them in unsentIds order.
 * Messages not listed in unsentIds (e.g. steers that already started executing) remain untouched in nextMessages.
 */
export function applyCancelUnsentSteers(
  messages: ChatMessage[],
  unsentIds: string[],
): { nextMessages: ChatMessage[]; returned: ChatMessage[] } {
  const cleanIds = unsentIds.map((id) => id.trim()).filter(Boolean);
  if (cleanIds.length === 0) {
    return { nextMessages: messages, returned: [] };
  }
  const idSet = new Set(cleanIds);
  const byId = new Map<string, ChatMessage>();
  const nextMessages: ChatMessage[] = [];
  for (const m of messages) {
    if (m.role === "user" && idSet.has(m.id)) {
      byId.set(m.id, m);
    } else {
      nextMessages.push(m);
    }
  }
  const returned: ChatMessage[] = [];
  for (const id of cleanIds) {
    const found = byId.get(id);
    if (found) returned.push(found);
  }
  return { nextMessages, returned };
}

/**
 * Merges returned unsent steer bubbles into targetSid's stored composer draft without affecting any other session.
 */
export function returnSteersToSessionDraftCache(
  targetSid: string,
  returnedMessages: ChatMessage[],
): ComposerDraftEntry {
  const current = getSessionDraftEntry(targetSid);
  const merged = mergeReturnedSteersIntoDraft(returnedMessages, current);
  setSessionDraftEntry(targetSid, merged);
  return merged;
}

// Rejected submissions are separate from cancelled queued steers. Never merge them into newer input.
export function createRejectedDrafts() {
  const waiting = new Map<string, ChatMessage[]>();
  const returned = new Map<string, Set<string>>();

  const restore = (sid: string, msg: ChatMessage) => {
    const current = getSessionDraftEntry(sid);
    if (current.draft || current.attachments.length || current.contextChips.length) return false;
    const entry = mergeReturnedSteersIntoDraft([msg], current);
    if (!msg.goalMode) entry.draft = msg.content;
    setSessionDraftEntry(sid, entry);
    return true;
  };

  return {
    list: (sid: string) => waiting.get(sid) ?? [],
    reject(sid: string, msg: ChatMessage) {
      // RPC rejection and the event stream can deliver different objects for the same message.
      const ids = returned.get(sid) ?? new Set<string>();
      if (ids.has(msg.id)) return;
      ids.add(msg.id);
      returned.set(sid, ids);
      if (restore(sid, msg)) return;
      const queue = waiting.get(sid) ?? [];
      waiting.set(sid, [...queue, msg]);
    },
    recover(sid: string, id: string) {
      const queue = waiting.get(sid);
      const msg = queue?.find((m) => m.id === id);
      if (!msg || !queue || !restore(sid, msg)) return false;
      if (queue.length === 1) waiting.delete(sid);
      else waiting.set(sid, queue.filter((m) => m.id !== id));
      return true;
    },
    prune(active: Set<string>) {
      for (const sid of returned.keys()) {
        if (!active.has(sid)) {
          waiting.delete(sid);
          returned.delete(sid);
        }
      }
    },
  };
}
