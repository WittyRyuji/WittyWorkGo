import type { CSSProperties } from "react";

// Clean minimalist side-profile anime girl with long flowing hair & ribbon accent (used when Sub-Agent has no avatar pack).
export function SubAgentAvatar({
  src,
  alt,
  size = 28,
  active = false,
  className = "",
  borderColor,
}: {
  src?: string;
  alt: string;
  size?: number;
  active?: boolean;
  className?: string;
  borderColor?: string;
}) {
  if (src && src.trim() !== "") {
    return (
      <img
        src={src}
        alt={alt}
        width={size}
        height={size}
        draggable={false}
        className={`shrink-0 rounded-full border object-cover object-center ${className}`}
        style={{
          width: size,
          height: size,
          borderColor: borderColor ?? "var(--border-strong)",
        }}
      />
    );
  }

  return (
    <span
      title={`${alt} · Default Iris Side-Profile Silhouette`}
      aria-label={alt}
      className={`inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full border ${className}`}
      style={{
        width: size,
        height: size,
        background: active
          ? "linear-gradient(155deg, rgba(108, 142, 232, 0.16) 0%, var(--bg-card) 100%)"
          : "linear-gradient(155deg, rgba(148, 163, 184, 0.12) 0%, var(--bg-card) 100%)",
        borderColor: borderColor ?? (active ? "var(--border-active)" : "var(--border-strong)"),
      }}
    >
      <img
        src="./image/iris_silhouette.png"
        alt={alt}
        width={size}
        height={size}
        draggable={false}
        className="h-full w-full object-contain object-bottom opacity-95 select-none"
        style={{
          transform: "scale(1.22) translateY(7%)",
          transformOrigin: "50% 60%",
        }}
      />
    </span>
  );
}

// Crisp watermark emblem layered subtly BEHIND Iris according to active Session Model (#3/#10).
export function ModelBackdropLogo({
  modelName,
  resolvedTheme,
  className = "",
  style,
}: {
  modelName: string;
  resolvedTheme: "light" | "dark";
  className?: string;
  style?: CSSProperties;
}) {
  const lower = modelName.toLowerCase();
  const isDark = resolvedTheme === "dark";

  // GPT / OpenAI signature 6-loop knot ("麻花" blossom)
  if (lower.includes("gpt") || lower.includes("openai") || lower.includes("o1") || lower.includes("o3") || lower.includes("o4")) {
    const stroke = isDark ? "#7FE3C0" : "#10A37F";
    return (
      <svg viewBox="0 0 120 120" fill="none" className={className} style={style} aria-hidden="true">
        <g transform="translate(60 60)" stroke={stroke} strokeWidth="5.4" strokeLinecap="round" strokeLinejoin="round">
          {[0, 60, 120, 180, 240, 300].map((deg) => (
            <g key={deg} transform={`rotate(${deg})`}>
              <path d="M-8 -13 C-22 -28, 2 -46, 18 -34 C30 -25, 22 -4, 9 4" />
            </g>
          ))}
          <polygon points="0,-13 11.2,-6.5 11.2,6.5 0,13 -11.2,6.5 -11.2,-6.5" strokeWidth="4.4" />
        </g>
      </svg>
    );
  }

  // Claude signature radial burst icon
  if (lower.includes("claude") || lower.includes("anthropic")) {
    const fill = isDark ? "#F5B895" : "#D97757";
    return (
      <svg viewBox="0 0 120 120" fill="none" className={className} style={style} aria-hidden="true">
        <g transform="translate(60 60)">
          {Array.from({ length: 12 }).map((_, i) => (
            <rect
              key={i}
              x="-3.8"
              y="-46"
              width="7.6"
              height="33"
              rx="3.8"
              fill={fill}
              transform={`rotate(${i * 30 + 12})`}
            />
          ))}
          <circle cx="0" cy="0" r="10.5" fill={fill} />
        </g>
      </svg>
    );
  }

  // Fusion multi-model triad constellation emblem
  if (lower.includes("fusion")) {
    const blue = isDark ? "#8FB0F7" : "#1A73E8";
    return (
      <svg viewBox="0 0 120 120" fill="none" className={className} style={style} aria-hidden="true">
        <circle cx="60" cy="60" r="42" stroke={blue} strokeWidth="3.2" strokeDasharray="6 6" />
        <path d="M60 26 L90 78 L30 78 Z" stroke={blue} strokeWidth="3.6" fill="none" />
        <circle cx="60" cy="26" r="7.5" fill={blue} />
        <circle cx="90" cy="78" r="7.5" fill="#10A37F" />
        <circle cx="30" cy="78" r="7.5" fill="#845EF7" />
      </svg>
    );
  }

  // Gemini iconic 4-point celestial diamond star
  const blue = isDark ? "#8FB0F7" : "#1A73E8";
  return (
    <svg viewBox="0 0 120 120" fill="none" className={className} style={style} aria-hidden="true">
      <path
        d="M60 10 C63 40, 80 57, 110 60 C80 63, 63 80, 60 110 C57 80, 40 63, 10 60 C40 57, 57 40, 60 10 Z"
        fill={blue}
      />
      <circle cx="92" cy="27" r="5.5" fill={blue} fillOpacity="0.7" />
    </svg>
  );
}
