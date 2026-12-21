// Minimal Node built-in ESM hook resolving extensionless relative TypeScript imports and Vite `*.md?raw` catalogs for zero-dep `node --test`.
import { registerHooks } from "node:module";
import { existsSync, readFileSync } from "node:fs";
import { fileURLToPath, pathToFileURL } from "node:url";
import { dirname, resolve } from "node:path";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (
      (specifier.startsWith("./") || specifier.startsWith("../")) &&
      context.parentURL?.startsWith("file:") &&
      !context.parentURL.includes("/node_modules/")
    ) {
      if (specifier.endsWith(".md?raw")) {
        const mdPath = resolve(dirname(fileURLToPath(context.parentURL)), specifier.slice(0, -4));
        return { url: `${pathToFileURL(mdPath).href}?raw`, shortCircuit: true };
      }
      if (
        !specifier.endsWith(".ts") &&
        !specifier.endsWith(".tsx") &&
        !specifier.endsWith(".js") &&
        !specifier.endsWith(".mjs")
      ) {
        const base = resolve(dirname(fileURLToPath(context.parentURL)), specifier);
        for (const ext of [".ts", ".tsx", ".js"]) {
          if (existsSync(base + ext)) {
            return nextResolve(pathToFileURL(base + ext).href, context);
          }
        }
      }
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url.startsWith("file:") && url.endsWith(".md?raw")) {
      const raw = readFileSync(fileURLToPath(url.slice(0, -4)), "utf8");
      return {
        format: "module",
        source: `export default ${JSON.stringify(raw)};`,
        shortCircuit: true,
      };
    }
    return nextLoad(url, context);
  },
});
