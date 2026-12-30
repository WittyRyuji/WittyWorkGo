// Adaptive 60fps smooth reveal buffer for streaming Markdown bubbles + strict React.memo isolation for completed messages.
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ChatAttachment, LanguageCode, ProjectFolderItem } from "../../bridge/types";
import { MarkdownTail } from "../../bridge/markdownTail";
import { MarkdownUnit } from "./ChatMarkdown";

export interface SmoothStreamingTextProps {
  content: string;
  streaming: boolean;
  lang: LanguageCode;
  liveBackend: boolean;
  projects: ProjectFolderItem[];
  activeProjectName?: string;
  onOpenLocalFile?: (pathOrAbs: string, highlightLines?: { start: number; end: number }) => void;
  onPreviewAttachment?: (att: ChatAttachment) => void;
  onRevealLayout?: () => void;
}

function prefersReducedMotion(): boolean {
  if (typeof document !== "undefined" && document.documentElement.dataset.reducedMotion === "true") {
    return true;
  }
  if (typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches) {
    return true;
  }
  return false;
}

function advanceSafeIndex(text: string, idx: number, cur: number): number {
  let next = Math.min(text.length, idx);
  if (next <= 0 || next >= text.length) return next;
  // Never bisect a UTF-16 surrogate pair (emoji / CJK Extension B).
  const prevCode = text.charCodeAt(next - 1);
  if (prevCode >= 0xd800 && prevCode <= 0xdbff) {
    next = Math.min(text.length, next + 1);
  }
  // Never reveal an unclosed Markdown link [label](long-url) mid-URL:
  // expanding a raw 120-char file:/// URL to 3 wrapped lines and then collapsing it to 1 line when ')' arrives
  // causes visible vertical layout bounce. Snap past ')' if already buffered, or hold before '[' until ')' arrives.
  const offset = Math.max(0, next - 241);
  const near = text.slice(offset, next);
  const lineStart = offset + near.lastIndexOf("\n") + 1;
  const opening = near.lastIndexOf("[");
  const openBracket = opening < 0 ? -1 : offset + opening;
  if (openBracket >= lineStart && next - openBracket <= 200 && text.length - openBracket <= 240) {
    const closeInSlice = text.indexOf(")", openBracket);
    const newlineAfterOpen = text.indexOf("\n", openBracket);
    const hasLinkSeq = text.indexOf("](", openBracket);
    const brokenAcrossLine = newlineAfterOpen >= 0 && (closeInSlice < 0 || newlineAfterOpen < closeInSlice);
    const looksLikeLink =
      !brokenAcrossLine &&
      ((hasLinkSeq >= 0 && hasLinkSeq < next + 4) ||
        (text[next - 1] === "]" && text[next] === "(") ||
        (closeInSlice < 0 && text.slice(openBracket, next).includes("](")));
    if (looksLikeLink) {
      if (
        closeInSlice >= next &&
        closeInSlice - openBracket <= 280 &&
        !text.slice(openBracket, closeInSlice).includes("\n")
      ) {
        next = closeInSlice + 1;
      } else if (closeInSlice < 0 && openBracket > cur) {
        return openBracket;
      } else if (closeInSlice < 0 && openBracket <= cur) {
        // Hold current reveal cursor cleanly until the closing ')' streams in (bounded to <=240 chars & same line).
        return cur;
      }
    }
  }
  // Avoid 1-frame flicker on paired markdown tokens (** / `` / ~~) or triple backtick fences when buffered.
  if (next < text.length) {
    const ch = text[next - 1];
    if (ch === "*" || ch === "`" || ch === "~") {
      while (next < text.length && text[next] === ch) {
        next += 1;
      }
    }
  }
  return next;
}

function SmoothStreamingTextInner({
  content,
  streaming,
  lang,
  liveBackend,
  projects,
  activeProjectName,
  onOpenLocalFile,
  onPreviewAttachment,
  onRevealLayout,
}: SmoothStreamingTextProps) {
  // Fresh streaming bubbles unfold from char 0; reopening an already long in-flight turn shows existing text immediately.
  const [shownLen, setShownLen] = useState<number>(() =>
    streaming && !prefersReducedMotion() && content.length <= 160 ? 0 : content.length,
  );
  const shownLenRef = useRef<number>(shownLen);
  const targetRef = useRef<string>(content);
  const carryRef = useRef<number>(0);
  const rafIdRef = useRef<number>(0);
  const lastTsRef = useRef<number>(0);

  const oldestRef = useRef(0);
  const catchup = useRef(false);
  const [visibility, setVisibility] = useState(0);
  useEffect(() => {
    const reveal = () => {
      if (!document.hidden) {
        catchup.current = true;
        setVisibility((n) => n + 1);
      }
    };
    document.addEventListener("visibilitychange", reveal);
    return () => document.removeEventListener("visibilitychange", reveal);
  }, []);
  const onOpenLocalFileRef = useRef(onOpenLocalFile);
  onOpenLocalFileRef.current = onOpenLocalFile;
  const onPreviewAttachmentRef = useRef(onPreviewAttachment);
  onPreviewAttachmentRef.current = onPreviewAttachment;
  const onRevealLayoutRef = useRef(onRevealLayout);
  onRevealLayoutRef.current = onRevealLayout;

  targetRef.current = content;

  useLayoutEffect(() => {
    if (streaming) {
      onRevealLayoutRef.current?.();
    }
  }, [shownLen, streaming]);

  useEffect(() => {
    const pending = content.length - shownLenRef.current;
    const now = performance.now();
    if (pending > 0 && !oldestRef.current) oldestRef.current = now;
    if (!streaming || prefersReducedMotion() || document.hidden || pending >= 8192 || catchup.current) {
      catchup.current =
        streaming && (pending >= 2048 || (oldestRef.current > 0 && now - oldestRef.current >= 40));
      oldestRef.current = 0;
      if (rafIdRef.current) {
        window.cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = 0;
      }
      carryRef.current = 0;
      if (shownLenRef.current !== content.length) {
        shownLenRef.current = content.length;
        setShownLen(content.length);
      }
      return;
    }

    // If upstream content was replaced/shortened (rare retry/reset), snap immediately.
    if (shownLenRef.current > content.length) {
      shownLenRef.current = content.length;
      carryRef.current = 0;
      setShownLen(content.length);
      return;
    }

    if (shownLenRef.current >= content.length) {
      return;
    }

    // Keep the existing rAF chase loop running seamlessly as new SSE bursts extend targetRef.current.
    if (rafIdRef.current) {
      return;
    }

    lastTsRef.current = performance.now();
    const tick = (now: number) => {
      const target = targetRef.current;
      // Keep short replies animated without building a backlog on long bursts.
      // 短回复渐进显示，积压时直接追平。
      const outstanding = target.length - shownLenRef.current;
      if (outstanding >= 8192 || (oldestRef.current && now - oldestRef.current >= 120)) {
        shownLenRef.current = target.length;
        setShownLen(target.length);
        carryRef.current = oldestRef.current = rafIdRef.current = 0;
        catchup.current = true;
        return;
      }
      const minFrameMs = 12;
      const elapsedMs = now - lastTsRef.current;
      if (elapsedMs < minFrameMs) {
        rafIdRef.current = window.requestAnimationFrame(tick);
        return;
      }
      const dt = Math.min(0.06, Math.max(0.004, elapsedMs / 1000));
      lastTsRef.current = now;
      const cur = shownLenRef.current;
      const backlog = target.length - cur;
      if (backlog <= 0) {
        rafIdRef.current = 0;
        carryRef.current = 0;
        return;
      }
      const rate = 190 + backlog * 42;
      carryRef.current += rate * dt;
      const whole = Math.floor(carryRef.current);
      if (whole >= 1) {
        carryRef.current -= whole;
        const next = advanceSafeIndex(target, Math.min(target.length, cur + whole), cur);
        if (next === cur) {
          // The timeout still applies to a stalled link or unpaired character.
          rafIdRef.current = window.requestAnimationFrame(tick);
          carryRef.current = 0;
          return;
        }
        shownLenRef.current = next;
        setShownLen(next);
        if (next >= target.length) {
          oldestRef.current = 0;
          rafIdRef.current = 0;
          carryRef.current = 0;
          return;
        }
      }
      rafIdRef.current = window.requestAnimationFrame(tick);
    };
    rafIdRef.current = window.requestAnimationFrame(tick);
  }, [content, streaming, visibility]);

  useEffect(() => {
    return () => {
      if (rafIdRef.current) {
        window.cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = 0;
      }
    };
  }, []);

  const visibleText =
    !streaming || shownLen >= content.length || content.length - shownLen >= 8192 || catchup.current
      ? content
      : content.slice(0, shownLen);

  const source = useRef(new MarkdownTail());
  const options = useMemo(
    () => ({
      lang,
      liveBackend,
      projects,
      activeProjectName,
      onOpenLocalFile: ((...args) => onOpenLocalFileRef.current?.(...args)) as typeof onOpenLocalFile,
      onPreviewAttachment: ((att) => onPreviewAttachmentRef.current?.(att)) as typeof onPreviewAttachment,
    }),
    [lang, liveBackend, projects, activeProjectName],
  );
  const units = source.current.update(visibleText, streaming);
  return (
    <div data-revealed={visibleText.length} data-expected={content.length}>
      {units.map((part, i) => (
        <MarkdownUnit
          key={part.start}
          mode={part.mode}
          text={part.text}
          active={streaming && i === units.length - 1}
          options={options}
        />
      ))}
    </div>
  );
}

export const SmoothStreamingText = memo(
  SmoothStreamingTextInner,
  (prev, next) =>
    prev.content === next.content &&
    prev.streaming === next.streaming &&
    prev.lang === next.lang &&
    prev.liveBackend === next.liveBackend &&
    prev.activeProjectName === next.activeProjectName &&
    prev.projects === next.projects &&
    prev.onOpenLocalFile === next.onOpenLocalFile &&
    prev.onPreviewAttachment === next.onPreviewAttachment,
);
