import fs from "node:fs";
import path from "node:path";
import type { Plugin } from "vite";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// Read-only local AAF pack streamer (/aaf-live/*) mirroring future Wails v3 Go AssetHandler (/aaf/*).
// Resolves %LOCALAPPDATA%\AAF\cache\iris-official\1.0.0 (or local iris-companion fallback) without mutating external dirs.
function aafLocalPreviewPlugin(): Plugin {
  const resolveRoot = (): string | null => {
    const localAppData = process.env.LOCALAPPDATA || "";
    const candidates = [
      path.join(localAppData, "AAF", "cache", "iris-official", "1.0.0"),
      path.join(process.env.USERPROFILE || "", ".gemini", "config", "plugins", "iris-companion"),
    ];
    for (const dir of candidates) {
      if (dir && fs.existsSync(dir)) return dir;
    }
    return null;
  };

  const mimeOf = (filePath: string): string => {
    const ext = path.extname(filePath).toLowerCase();
    if (ext === ".mp4") return "video/mp4";
    if (ext === ".webm") return "video/webm";
    if (ext === ".jpg" || ext === ".jpeg") return "image/jpeg";
    if (ext === ".png") return "image/png";
    if (ext === ".wav") return "audio/wav";
    if (ext === ".mp3") return "audio/mpeg";
    if (ext === ".ogg") return "audio/ogg";
    if (ext === ".toml") return "text/plain; charset=utf-8";
    return "application/octet-stream";
  };

  return {
    name: "wittyworkgo-aaf-live-preview",
    configureServer(server) {
      server.middlewares.use("/aaf-live", (req, res, next) => {
        const root = resolveRoot();
        const urlPath = decodeURIComponent((req.url || "/").split("?")[0]);

        if (urlPath === "/manifest.json") {
          res.setHeader("Content-Type", "application/json; charset=utf-8");
          if (!root) {
            res.end(JSON.stringify({ available: false }));
            return;
          }
          const hasAssetsSub = fs.existsSync(path.join(root, "assets", "video"));
          const prefix = hasAssetsSub ? "/aaf-live/assets" : "/aaf-live";
          // Strictly honors WittyWorkGo embedded AAF constraints: stroll disabled, top-perch removed!
          res.end(
            JSON.stringify({
              available: true,
              packId: "iris-official",
              name: "Iris",
              strollEnabled: false,
              topPeekDisabled: true,
              states: {
                idle: `${prefix}/video/green_idle_loop.mp4`,
                working: `${prefix}/video/green_working_baroque_loop.mp4`,
                asking: `${prefix}/video/green_asking_loop.mp4`,
                error: `${prefix}/video/green_error_loop.mp4`,
                done: `${prefix}/video/green_working_to_done_idle.mp4`,
              },
              peeks: {
                side: [
                  `${prefix}/video/green_peek_curious.mp4`,
                  `${prefix}/video/green_peek_impatient.mp4`,
                  `${prefix}/video/green_peek_bored.mp4`,
                ],
                bottom: `${prefix}/video/green_peek_bottom.mp4`,
              },
              fallbackImage: `${prefix}/anchors/P_Green_Idle.jpg`,
            }),
          );
          return;
        }

        if (!root) {
          res.statusCode = 404;
          res.end("Local AAF pack not found");
          return;
        }

        const rel = urlPath.replace(/^\/+/, "");
        const resolved = path.resolve(root, rel);
        // Strict root containment guard (no path traversal)
        if (!resolved.startsWith(path.resolve(root)) || !fs.existsSync(resolved) || fs.statSync(resolved).isDirectory()) {
          next();
          return;
        }

        const stat = fs.statSync(resolved);
        const contentType = mimeOf(resolved);
        const range = req.headers.range;

        res.setHeader("Accept-Ranges", "bytes");
        res.setHeader("Content-Type", contentType);
        res.setHeader("Cache-Control", "public, max-age=3600");

        if (range) {
          const match = /bytes=(\d*)-(\d*)/.exec(range);
          const start = match?.[1] ? parseInt(match[1], 10) : 0;
          const end = match?.[2] ? Math.min(parseInt(match[2], 10), stat.size - 1) : stat.size - 1;
          if (start >= stat.size || start > end) {
            res.statusCode = 416;
            res.end();
            return;
          }
          res.statusCode = 206;
          res.setHeader("Content-Range", `bytes ${start}-${end}/${stat.size}`);
          res.setHeader("Content-Length", String(end - start + 1));
          fs.createReadStream(resolved, { start, end }).pipe(res);
          return;
        }

        res.statusCode = 200;
        res.setHeader("Content-Length", String(stat.size));
        fs.createReadStream(resolved).pipe(res);
      });
    },
  };
}

// Wails v3 compatible Vite configuration: emits relative assets into desktop/dist for Go //go:embed.
export default defineConfig({
  plugins: [react(), tailwindcss(), aafLocalPreviewPlugin()],
  base: "./",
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
