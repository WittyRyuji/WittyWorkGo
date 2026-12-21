// Frontend localization runtime backed directly by desktop/ui/locale/{en-US,zh-CN}.md (single source of truth).
import enCatalogRaw from "../locale/en-US.md?raw";
import zhCatalogRaw from "../locale/zh-CN.md?raw";
import type { LanguageCode } from "./types";

const ENTRY_PATTERN = /^([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)*): (.+)$/;

export function parseLocaleMarkdown(raw: string): Record<string, string> {
  const result: Record<string, string> = {};
  for (const rawLine of raw.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const match = ENTRY_PATTERN.exec(line);
    if (!match) continue;
    try {
      const val = JSON.parse(match[2]);
      if (typeof val === "string") {
        result[match[1]] = val;
      }
    } catch {
      // Malformed lines are caught at compile/test time by audit_repo.go and Go core/locale tests.
    }
  }
  return result;
}

const CATALOGS: Record<LanguageCode, Record<string, string>> = {
  "en-US": parseLocaleMarkdown(enCatalogRaw),
  "zh-CN": parseLocaleMarkdown(zhCatalogRaw),
};

export function getLocaleCatalog(lang: LanguageCode): Readonly<Record<string, string>> {
  return CATALOGS[lang] ?? CATALOGS["en-US"];
}

export function hydrateLocaleCatalog(
  lang: LanguageCode,
  entries: Array<{ key: string; value: string }>,
): void {
  const target = CATALOGS[lang];
  if (!target || !Array.isArray(entries)) return;
  for (const item of entries) {
    if (item && typeof item.key === "string" && typeof item.value === "string") {
      target[item.key] = item.value;
    }
  }
}

export function t(lang: LanguageCode, key: string, vars?: Record<string, string | number>): string {
  const base = CATALOGS[lang]?.[key] ?? CATALOGS["en-US"][key] ?? key;
  if (!vars) return base;
  return base.replace(/\{(\w+)\}/g, (_, k: string) => (k in vars ? String(vars[k]) : `{${k}}`));
}
