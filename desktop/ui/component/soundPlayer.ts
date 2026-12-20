// Crisp notification audio player using bundled WAV chimes with synthesized fallback.

export type SoundKind = "question" | "complete" | "error";

const DEFAULT_SOUND_MAP: Record<SoundKind, string> = {
  question: "./sound/question.wav",
  complete: "./sound/complete.wav",
  error: "./sound/error.wav",
};

const activeAudioCache = new Map<string, HTMLAudioElement>();

function resolvePlayableSoundSrc(kind: SoundKind, configured?: string): string {
  const raw = (configured ?? "").trim();
  if (!raw) {
    return DEFAULT_SOUND_MAP[kind];
  }
  if (
    raw.startsWith("./") ||
    raw.startsWith("/") ||
    raw.startsWith("data:") ||
    raw.startsWith("blob:") ||
    raw.startsWith("http://") ||
    raw.startsWith("https://")
  ) {
    return raw;
  }
  return DEFAULT_SOUND_MAP[kind];
}

let sharedAudioCtx: AudioContext | null = null;

function playFallbackSynth(kind: SoundKind): void {
  try {
    const AudioCtx =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) return;
    if (!sharedAudioCtx || sharedAudioCtx.state === "closed") {
      sharedAudioCtx = new AudioCtx();
    }
    const ctx = sharedAudioCtx;
    if (ctx.state === "suspended") {
      void ctx.resume().catch(() => {});
    }
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "triangle";
    const freqs =
      kind === "complete"
        ? [587.33, 880.0]
        : kind === "question"
          ? [523.25, 659.25]
          : [311.13, 220.0];
    osc.frequency.setValueAtTime(freqs[0], ctx.currentTime);
    osc.frequency.setValueAtTime(freqs[1], ctx.currentTime + 0.095);
    gain.gain.setValueAtTime(0.38, ctx.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.002, ctx.currentTime + 0.3);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start();
    osc.stop(ctx.currentTime + 0.31);
  } catch {
    // Ignore autoplay restriction in headless environments.
  }
}

export function playNotificationSound(
  kind: SoundKind,
  configuredSrc?: string,
  volume = 0.92,
): void {
  const src = resolvePlayableSoundSrc(kind, configuredSrc);
  try {
    let audio = activeAudioCache.get(src);
    if (!audio) {
      audio = new Audio(src);
      audio.preload = "auto";
      activeAudioCache.set(src, audio);
    }
    audio.volume = Math.min(1, Math.max(0.1, volume));
    audio.currentTime = 0;
    const playPromise = audio.play();
    if (playPromise && typeof playPromise.catch === "function") {
      playPromise.catch(() => playFallbackSynth(kind));
    }
  } catch {
    playFallbackSynth(kind);
  }
}
