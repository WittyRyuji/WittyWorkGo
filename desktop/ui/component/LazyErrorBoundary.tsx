// Lightweight React ErrorBoundary protecting React.lazy code-split chunks from tearing down the whole app tree.
import { Component, type ErrorInfo, type ReactNode } from "react";
import type { LanguageCode } from "../bridge/types";

interface LazyErrorBoundaryProps {
  fallbackLabel?: string;
  resetKey?: string | number;
  lang?: LanguageCode;
  children: ReactNode;
}

interface LazyErrorBoundaryState {
  hasError: boolean;
  errorMessage: string;
}

export class LazyErrorBoundary extends Component<LazyErrorBoundaryProps, LazyErrorBoundaryState> {
  state: LazyErrorBoundaryState = { hasError: false, errorMessage: "" };

  static getDerivedStateFromError(error: unknown): LazyErrorBoundaryState {
    return {
      hasError: true,
      errorMessage: error instanceof Error ? error.message : String(error),
    };
  }

  componentDidUpdate(prevProps: LazyErrorBoundaryProps): void {
    if (this.state.hasError && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ hasError: false, errorMessage: "" });
    }
  }

  componentDidCatch(_error: unknown, _info: ErrorInfo): void {
    // Keep error contained inside the boundary so the main workspace shell stays responsive.
  }

  render() {
    if (this.state.hasError) {
      const zh = this.props.lang === "zh-CN";
      return (
        <div
          className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-[12px]"
          style={{ color: "var(--text-secondary)" }}
        >
          <span className="font-medium" style={{ color: "var(--status-err)" }}>
            {this.props.fallbackLabel || (zh ? "面板加载失败" : "Failed to load panel")}
          </span>
          {this.state.errorMessage && (
            <span className="font-code max-w-[360px] truncate text-[11px]" style={{ color: "var(--text-faint)" }}>
              {this.state.errorMessage}
            </span>
          )}
          <button
            type="button"
            onClick={() => this.setState({ hasError: false, errorMessage: "" })}
            className="calm-ctl cursor-pointer rounded-[6px] border px-3 py-1 text-[11.5px]"
            style={{
              background: "var(--bg-card)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            {zh ? "重试" : "Retry"}
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}
