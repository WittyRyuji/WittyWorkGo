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
