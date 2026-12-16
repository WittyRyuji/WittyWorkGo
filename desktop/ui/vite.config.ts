import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// Wails v3 Vite configuration: serves static files from asset/ and emits temporary build output into ui/dist for Go //go:embed.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  base: "./",
  publicDir: "asset",
  resolve: {
    dedupe: [
      "@codemirror/state",
      "@codemirror/view",
      "@codemirror/language",
      "@codemirror/autocomplete",
      "@codemirror/commands",
      "@codemirror/search",
    ],
  },
  server: {
    port: 5173,
    strictPort: true,
    host: "127.0.0.1",
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
  },
});
