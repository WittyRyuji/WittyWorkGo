# WittyWorkGo Phase 3 — Desktop UI & AAF Architecture Specification (`desktop/`)

> Status: **DRAFT FOR APPROVAL** (2026-12-14)  
> Scope: Native **Wails v3** desktop host (`package desktop`), **AI + Review ADE** (`Standard` & `PRO` dual-mode workbench), **UX-Reborn** visual & motion language (**S3 Neutral Dark + AG-Style Airy Light**, `>= 90%` frosted density, calm grounded physics + one-shot selection sweep), **Open Agent Avatar Framework (AAF v1)**, complete **`core/locale`** (`SurfaceDesktop = 1`, `en-US` default), **Interface Settings**, **Providers/ACP management**, and **`DataWitty` streaming chat**.  
> Frozen Boundary: `package temp` remains **strictly frozen** throughout Phase 3–7 (retained only as a `--legacy` fallback reference until deleted cleanly at the end of Phase 7).

---

## 1. Product Positioning & Spatial Architecture

WittyWorkGo is **NOT** a heavy IDE (`VS Code = Coding + AI`), and **NOT** a pure chat wrapper or game character showcase. It is an **AI-Native ADE (`AI + Review`)** built around **「安心 + Cool」** (calm, grounded, high-craft precision) with a living, user-customizable **Agent Avatar Framework (AAF)**.

### 1.1 Unified Window Skeleton (Chrome Tabs + Right-Aligned Mode Switch)

```text
+---------------------------------------------------------------------------------------------------+
| ✦ WittyWorkGo   | [ Shard Roll Guard × ] [ Phase 3 ADE × ] [ + ]          [ Standard | PRO ] — □ × |
+-----------------+---------------------------------------------------+-----------------------------+
| PROJECTS        |                                                   |  Team 5 | Review       ⤢ ⇥  |
|   ▾ WittyWorkGo |   (Standard Mode: Spacious AI Conversation)       | +-------------------------+ |
|     shard.go    |                                                   | |  ✦   Orbiting Starburst | |
|                 |               [ Right-aligned User Capsule ]      | |    ╭── AAF Stage ──╮    | |
| SESSIONS        |                                                   | |   ✦ (Full-Body Alpha) ✦ | |
| ▌● Shard Guard  |   (GIF) Iris · Gemini 4                           | |  [Iris · Wave · Swap]   | |
|    Phase 3 ADE  |   Clean full-width Markdown prose (no outer box)  | +-------------------------+ |
|    Locale       |   + Shiki syntax-highlighted snippet              |       [ (Avatar) Iris ]     |
|                 |   [ shard.go +6 -2 ]  [ session_design.md ]       |              ┃              |
| (Clean airy     |                                                   |       ┏━━━━━━┻━━━━━━┓       |
|  whitespace)    |                                                   |    CODERS       VERIFIERS   |
| --------------- |                                                   |   ════════      ════════    |
| Appearance      |   [ Ask Iris... · Model · Effort · @Team · Send ] |  [Go Coder]    [QA Runner]  |
| Settings        |   [ Ctx 18% · 23.5K/128K       23,480 tok · 68t/s]|  [UI Coder]    [Researcher] |
+-----------------+---------------------------------------------------+-----------------------------+
```

### 1.2 Dual-Mode ADE Transitions (`Standard` ↔ `PRO`)

| Zone | **Standard Mode (Default · `AI + Review`)** | **PRO Mode (One-Click Programmer Direct-Edit)** |
| :--- | :--- | :--- |
| **Top Titlebar (`40px`)** | Far-left: **Product name only** (`✦ WittyWorkGo`, zero path/session clutter). Middle: **Chrome-style horizontal session tabs** (`Tab ×`, `+`, smooth width expand/collapse). Far-right (beside `— □ ×`): **`Standard \| PRO`** segmented switch. **Zero brightness/opacity sliders in main UI.** | Identical Chrome-style session tabs & window chrome; **`PRO`** active on top-right. |
| **Left Sidebar (`216px`, collapsible)** | Pure top-down navigation: `PROJECTS` → `SESSIONS` (with `⌘K` quick filter & relative timestamps) → generous clean whitespace → bottom-left pinned `Appearance` & `Settings`. **Never places character/team cards here.** | Adds compact `PROJECT FILES` (active/changed files & docs) above `SESSIONS`, preserving the exact same bottom `Appearance / Settings` muscle memory. |
| **Center Primary Stage** | Uncramped **AI Conversation ("左你右我")**: right-aligned User capsule, left-aligned Model-Based animated GIF avatar + bubble-free Markdown prose + clickable Diff/Doc review chips + compact precision composer (Model, Reasoning Effort, `@Team`, Context/Attach, Token ring). | **Lightweight Direct-Edit Code & Doc Workbench** (`Edit \| Diff \| Doc Preview`, `Format / Save`): **CodeMirror 6 + Shiki** multi-language syntax highlighting, direct local editing & atomic save, line-range selection floating **`✦ Ask Iris about L42–46`** trigger — zero VS Code terminal/LSP bloat. |
| **Right Contextual Panel (`380px–720px` draggable, collapsible & expandable `⤢`)** | Tabs: **`Team`** (default) \| **`Review`**. Clicking any file chip in Chat smoothly flips to **`Review`**. Under **`Team`**, uses a **Top-to-Bottom Layout**: **Top (~54%)** hosts the full-width **Orbiting Starburst (`✦ 星芒环绕`) Full-Body AAF Stage** (tilted dual celestial rings + orbiting 4-point starbursts wrapping behind/in-front of the alpha/chroma-key figure + drifting white iris petals + status/Swap dock); **Bottom (~46%)** renders the **Top-Down Mindmap Org Architecture** (`Iris · Main` centered ROOT portrait card → straight luminous vertical stem & T-bus light bar → symmetric 2-column `CODERS` & `VERIFIERS` branches). | Tabs: **`AI Chat`** (default, 100% parity with Standard: `@Team`, `Upload`, Context % ring, Token count & live TPS) \| **`Team`** (1-click access to the exact same Top-to-Bottom Starlight AAF Stage + Mindmap Org Tree). |

---

## 2. Locked Dual-Theme Color & Glass System

Design North Star: **S3 Pure Neutral Cool-Gray Dark** + **AG-Style (Antigravity) Airy Luminous Light**, enforcing a mandatory **`>= 90%` Panel Surface Density floor** (default **`92%`**, user range **`90%–100%`**) so text and syntax-highlighted code remain razor-sharp over any custom user wallpaper.

### 2.1 Semantic Color Tokens

| Token | **Dark · S3 Neutral Cool-Gray (Locked)** | **Light · Spotless Pure-White (92%+)** | Role & Perceptual Layer |
| :--- | :--- | :--- | :--- |
| `--bg-canvas` | `#0A0A0C` (`L 5%`) | `#F5F6F8` | `L0` Window fallback / outer frost |
| `--bg-rail` | `rgba(18, 19, 22, var(--density))` (`#121316`, `L 9%`) | `rgba(250, 250, 251, var(--density))` (`#FAFAFB`) | `L1` Titlebar, Left Sidebar, Right Panel chrome |
| `--bg-surface` | `rgba(24, 26, 31, var(--density-main))` (`#181A1F`, `L 13%`) | `rgba(255, 255, 255, var(--density-main))` (`#FFFFFF`) | `L2` Primary Chat / PRO Editor workspace |
| `--bg-elevated` | `rgba(34, 36, 43, var(--density-card))` (`#22242B`, `L 18%`) | `rgba(255, 255, 255, 0.98)` (`#FFFFFF` + `#E5E8EE` border) | `L3` Code blocks, Diff cards, Composer (crisp white cards, zero muddy gray wash) |
| `--bg-hover` | `rgba(44, 47, 56, 0.94)` (`#2C2F38`, `L 23%`) | `#F4F5F7` | `L4` Quiet grounded hover / user pill |
| `--border-hairline` | `rgba(255, 255, 255, 0.11)` | `#EAECEF` (`rgba(15, 23, 42, 0.08)`) | `1px` structural dividers |
| `--border-active` | `rgba(108, 142, 232, 0.52)` | `rgba(26, 115, 232, 0.36)` | Selected item rim |
| `--text-primary` | `#ECEEF2` | `#111318` | Main body & code foreground (WCAG AAA) |
| `--text-secondary` | `#969AA6` | `#5B6270` | Timestamps, secondary labels, inactive tabs |
| `--accent` | `#6C8EE8` | `#1A73E8` | Primary CTA, active indicator rail, active org beam |
| `--accent-ink` | `#8FB0F7` | `#1565D8` | High-contrast accent text & links |
| `--accent-tint` | `rgba(108, 142, 232, 0.17)` | `#EFF6FF` (`rgba(26, 115, 232, 0.09)`) | Selected row/chip spotless sky-white tint |
| `--sweep-sheen` | `rgba(147, 185, 255, 0.28)` | `rgba(26, 115, 232, 0.22)` | One-shot diagonal selection sweep flash |
| `--status-ok` / `warn` / `err` | `#47B881` / `#E0A44B` / `#E06C75` | `#138A5B` / `#C47F17` / `#D13B4B` | Diff `+`/`-`, active agents, validation |

### 2.2 Three-Layer Custom Wallpaper Protection Stack

Controlled exclusively inside **`Appearance` Settings** (never cluttering the main window titlebar):
1. **Layer 0 · User Wallpaper**: Local image served via Wails v3 `AssetHandler` (`/wallpaper`), `object-fit: cover`, configurable `BackgroundBlur` (`0–24px`, default `12px`).
2. **Layer 1 · Adaptive Scrim**: Automatic theme-matched protective veil tuned to `BackgroundOpacity` (`0%–35%` wallpaper visibility).
3. **Layer 2 · High-Density Frosted UI (`>= 90%`)**: `--density` clamped strictly in **`[0.90, 1.00]`** (default **`0.92`**) with `backdrop-filter: blur(18px) saturate(135%)` — guaranteeing crystal readability across both Light and Dark themes.
4. **Optional AAF Accent Mode (`accentMode: "fixed" | "aaf"`)**: Defaults to `"fixed"` (`#6C8EE8` Dark / `#257AF5` Light); when set to `"aaf"`, reads `manifest.json`'s optional `"accent"` hex and applies OKLCH luminance/saturation clamping so contrast never breaks.

---

## 3. Motion Physics & Grounded Interaction Language

Base curve: **Silk Fluid Damping** (`cubic-bezier(0.22, 1, 0.36, 1)` · Motion spring `stiffness: 280, damping: 30, mass: 0.9`).

### 3.1 Three Hard Restraint Laws
1. **Zero Hover Jitter**: Buttons, sidebar rows, tabs, and list items **NEVER** shift via `translateY` or `scale` on hover. Hover transitions strictly surface tone & `1px` border (`140ms ease-out`).
2. **Zero Oversized Mouse Spotlight Halos**: No blurry radial spotlight blobs tracking the pointer.
3. **Unmistakable 3-Cue Active State + One-Shot Angled Satin & Orbital Rim Sweep**: Every selected session, Chrome tab, file chip, mode pill, or Agent-tan node locks into **2.5–3px accent rail + translucent `--accent-tint` fill + high-contrast label**, accompanied by a single **`920–980ms` angled satin highlight + conic orbital rim sweep** (`select-sweep`) on click to confirm selection with composed, tangible weight.

### 3.2 Complete Choreography Table

| # | Interaction | Mechanism & Timing | Source / License |
| :---: | :--- | :--- | :--- |
| 1 | **One-Shot Angled Satin & Orbital Rim Sweep** | Unhurried `920ms` angled (`112°`) satin sheen + `980ms` `conic-gradient` border wrap (`--silk`) on click across selected session, tab, chip, Agent-tan, or mode toggle | Native CSS (Apache-2.0) |
| 2 | **Native Chrome Session Tabs** | Seated active tab (`inset 0 2px 0 --accent`, zero flying pill); `+` open / `×` close animate width smoothly (`200ms`, `--silk`) | `motion/react` (MIT) |
| 3 | **Standard ↔ PRO Morph** | Spring flex redistribution (`280ms`, `280/30`) between Center & Right panes without white flash | `motion/react` (MIT) |
| 4 | **Dynamic AI Thought Pill** | Spring expand/collapse for reasoning/tool trace + **non-glaring Satin Ink Shimmer** gliding across solid legible base text (`2.8s`) | Native CSS + `motion/react` (MIT) |
| 5 | **Blur-Fade Stagger & Stream Cursor** | New message blocks, Diff hunks & Doc switches enter with `blur(4px) → 0` + `5px` lift (`280ms`); breathing `2px` azure stream cursor | Magic UI `BlurFade` pattern (MIT) |
| 6 | **Line Selection `Ask Iris` Pill** | Selecting lines in PRO/Review springs `Ask Iris about Lx–Ly` (`scale 0.92 → 1`, `180ms`) | `motion/react` (MIT) |
| 7 | **Diff Hunk `Approve` Collapse** | Emerald border confirm (`140ms`) → smooth height collapse (`260ms`) into compact approved summary | `motion/react` (MIT) |
| 8 | **Number Ticker** | Smooth `tabular-nums` interpolation (`380ms`) for tokens, elapsed seconds, and `+N -M` counters | Magic UI `NumberTicker` pattern (MIT) |
| 9 | **AAF Double-Buffer Full-Body Stage & Zero-Stutter Organic Starlight Constellation** | Dual transparent `<video>`/`<img>`/chroma-key `<canvas>` layers (`object-fit: contain; object-position: bottom center`, `260ms` crossfade) framed by a zero-React-re-render dual high-DPI `<canvas>` + GPU-transform constellation: serene ~60s orbit around Iris's lower torso (`cy=66%`, hard face-exclusion guard so Iris's face is NEVER blocked), tapered multi-gradient color/luminance star ribbons + comet-tail wakes (zero rigid uniform dashed ellipses), organic dual-harmonic bobbing, real 3D depth sizing (`0.64x..1.22x`), and independent celestial twinkling bound 1:1 to concrete Sub-Agents | Native Canvas/CSS + `motion/react` (MIT) |
| 10 | **Top-Down 0px-Seam Mindmap Light-Bar Circuit** | Vertical top-to-bottom layout: full-width AAF Stage on top, centered `Iris · Main (ROOT)` below, connected via a single unbroken SVG orthogonal T-bus (`0px` seam at root bottom & framed group top bars, `pathLength="100"` conduction pulses + circular junction pin) directly into symmetric framed `CODERS` (blue) & `VERIFIERS` (emerald) top luminous light bars | Native SVG/CSS + `motion/react` (MIT) |
| 11 | **System Polish & Accessibility** | `⌘K` command modal scale-fade, sidebar collapse slide, AAF `.zip` drag-drop glow, toast stack, full `prefers-reduced-motion` instant cut | `shadcn/ui` (MIT) + `motion/react` (MIT) |

> **License Hygiene Note**: All third-party frontend primitives are strictly **MIT** (`React`, `Vite`, `Tailwind CSS`, `shadcn/ui`, `motion/react`, `Magic UI` open components, `Shiki`, `CodeMirror 6`, `unified/remark/rehype`). Any visual inspiration from Commons-Clause libraries (such as `react-bits`) is implemented cleanly from scratch in-repo under **Apache-2.0**.

---

## 4. Open Agent Avatar Framework (`AAF v1`) Specification

### 4.1 `core.DataLocal` Extension (`<DataRoot>/avatar/`)

Adds one singular top-level directory matching `docs/layout_spec.md` (worst-case relative path `avatar\iris-default\motion\delegating.webm` = **42 chars**, strictly within the locked **44-char** `MAX_PATH` budget):

```text
<DataRoot>/avatar/
├── bindings.json                      # Model-ID -> avatar pack/gif overrides + Agent Seat (main / coders.* / verifiers.*) -> pack_id
└── <pack_id>/                         # Lowercase [a-z0-9-_] folder name (supports drag-and-drop .zip import)
    ├── manifest.json                  # AAF v1 schema: name, version, author, accent, anchor, motions{}, voices{}
    ├── avatar.gif                     # Animated or static portrait for Left-Agent chat rows & org nodes (.gif/.webp/.apng/.png)
    ├── motion/                        # Optional state clips (transparent VP9 .webm / .mp4 / .gif / .webp / .png fallback)
    │   ├── idle.webm                  # Required fallback if motion/ is present; missing states degrade to idle -> avatar
    │   ├── thinking.webm
    │   ├── speaking.webm
    │   ├── delegating.webm
    │   ├── working.webm
    │   ├── happy.webm
    │   └── error.webm
    └── voice/                         # Optional event audio clips (.ogg / .mp3 / .wav), independently muteable
        ├── greet.ogg
        ├── done.ogg
        └── alert.ogg
```

### 4.2 `manifest.json` Minimal Contract & Graceful Degradation

```json
{
  "schemaVersion": 1,
  "id": "iris-default",
  "name": "Iris",
  "author": "WittyWorkGo",
  "accent": "#6C8EE8",
  "framing": "full-body",
  "alphaBackground": true,
  "chromaKey": false,
  "starlightBackdrop": true,
  "anchor": { "x": 0.5, "y": 1.0, "scale": 1.0 },
  "avatar": "avatar.gif",
  "motions": {
    "idle": "motion/idle.webm",
    "thinking": "motion/thinking.webm",
    "speaking": "motion/speaking.webm",
    "delegating": "motion/delegating.webm",
    "working": "motion/working.webm"
  },
  "voices": {
    "done": "voice/done.ogg"
  }
}
```

- **Zero-Barrier Authoring**: A pack with **just a single `avatar.png` or `idle.gif`** is 100% valid — missing motion states cascade gracefully (`requested -> idle -> avatar`), and users can swap individual `Image` / `Video` / `Voice` slots directly from the AAF Stage `Swap Pack` panel without hand-editing JSON.
- **Zero-Copy Streaming**: Served locally through Wails v3 `AssetHandler` (`/aaf/<pack_id>/<relpath>` with strict `filepath.Clean` + root containment check, HTTP `Range` support for smooth `.webm`/`.mp4` scrubbing, zero Base64 IPC overhead).
- **Safe `.zip` Import**: Enforces zip-slip prevention, allowed media extensions allowlist, max file count (`64`), and max unpacked pack size (`64 MiB`).
- **Built-in Default Pack**: Embeds `iris_avatar.jpg` as fallback `iris-default` so fresh installs render Iris immediately with zero external downloads.

---

## 5. `package desktop` Go Architecture & Wails v3 Integration

Strictly adheres to `docs/layout_spec.md` & `docs/go_style_guide.md` (**NO `internal/`**, single lowercase singular package name `desktop`, one `.h`-style `desktop.go`, one consolidated `desktop_test.go`, bilingual doc comments on every declaration).

### 5.1 Repository Layout

```text
desktop/
├── desktop.go                         # Contract header: Config, App, NewApp, AssetHandler, Wails v3 lifecycle
├── launch_windows.go                  # //go:build windows && desktop — pure-Go CGO_ENABLED=0 Windows Wails v3 WebView2 window & bindings
├── launch_stub.go                     # //go:build !(windows && desktop) — headless/CI stub keeping 6-target CGO_ENABLED=0 CI green
├── service_session.go                 # SessionService: tabs, sidebar catalog, 3-turn instant window, LoadPageBefore, DataWitty stream, lazy A->B switch
├── service_provider.go                # ProviderService: BYOK API (SecretBox), ChatGPT PKCE, Grok Device OAuth, ACP presets (Antigravity/Devin/Factory), efforts
├── service_settings.go                # SettingsService: InterfaceSettings (>=90% density, wallpaper, theme, fonts, zoom, mode) + core/locale SurfaceDesktop bundle
├── service_workspace.go               # WorkspaceService: workspace.json, lightweight file tree, file read, PRO scoped write + gofmt, git diff/hunk preview
├── service_avatar.go                  # AvatarService: AAF v1 pack discovery, manifest validation, slot upload (Image/Video/Voice), safe .zip import, model/seat bindings
├── desktop_test.go                    # Consolidated white-box unit tests (runs 100% headless under CGO_ENABLED=0)
├── ui/                                # Frontend styling tokens (tokens.css), shadcn/ui primitives, custom ADE & AAF components
├── src/                               # React 19 + TS + Vite app (stores, views: Standard / PRO / Settings / Providers, Shiki, CodeMirror 6, Motion)
└── bridge/                            # Typed Wails v3 RPC + DataWitty event stream client adapters (with browser dev mock fallback)
```

> **Platform Scope & Windows `CGO_ENABLED=0` Guarantee**:
> - **Phase 3 Desktop Target**: **Windows native (`CGO_ENABLED=0`)** exclusively — Wails v3 on Windows uses pure-Go WebView2 COM bindings with zero CGo toolchain required. macOS and Linux desktop webview targets are explicitly deferred until after Windows stabilizes.
> - **CI Compatibility**: The Wails v3 window bootstrap lives strictly in `launch_windows.go` (`//go:build windows && desktop`, `CGO_ENABLED=0`), while `launch_stub.go` (`//go:build !(windows && desktop)`) keeps all 5 Go domain services, `desktop_test.go`, and the 6-platform headless `CGO_ENABLED=0` cross-build CI green without CGo dependencies.

### 5.2 `core` Minimal Schema Extensions (Phase 3 Prerequisite)

1. **`core/data_local.go`**: Add `AvatarDir()`, `AvatarBindingsFile()`, `AvatarPackDir(packID)`, `AvatarManifestFile(packID)` + create `avatar/` inside `EnsureBaseDirs()`.
2. **`core/settings.go`**: Extend `InterfaceSettings` (with safe defaults & normalization clamping; preserves all existing keys):
   - `PanelDensity float64` (`json:"panelDensity,omitempty"`, clamped **`[0.90, 1.00]`**, default **`0.92`**)
   - `BackgroundImage string` (`json:"backgroundImage,omitempty"`)
   - `BackgroundOpacity float64` (`json:"backgroundOpacity,omitempty"`, clamped `[0.00, 0.35]`, default `0.18`)
   - `BackgroundBlur int` (`json:"backgroundBlur,omitempty"`, clamped `[0, 24]`, default `12`)
   - `WorkspaceMode string` (`json:"workspaceMode,omitempty"`, `"standard"` | `"pro"`, default `"standard"`)
   - `AccentMode string` (`json:"accentMode,omitempty"`, `"fixed"` | `"aaf"`, default `"fixed"`)
   - `ReducedMotion bool` (`json:"reducedMotion,omitempty"`)
3. **`core/locale/desktop/{en-US,zh-CN}.md`**: Expand desktop catalog for ADE chrome (`Standard`/`PRO`, Chrome tabs, Diff/Doc Review, PRO editor actions, AAF Team Stage & Swap Pack, Appearance wallpaper/density controls, Providers/ACP full native dialogs), strictly passing CI key + `{placeholder}` parity tests.

---

## 6. Phase 3 Implementation Roadmap (Incremental Verification)

| Milestone | Scope | Verification Gate |
| :--- | :--- | :--- |
| **M3.1 · Core & Go Services** | Extend `core/data_local.go`, `core/settings.go`, `core/locale/desktop/*.md`; implement `desktop/desktop.go` + all 5 `service_*.go` + `desktop_test.go` | `CGO_ENABLED=0 WITTYCODE_OFFLINE=1 go test -race -cover ./...`, bilingual audit = 0, zip-slip & path-confinement tests green |
| **M3.2 · Design System & Frontend Shell** | Initialize Vite + React 19 + TS + Tailwind v4 + `shadcn/ui` + `motion/react` + `tokens.css` (S3 Dark + AG Light, `>= 90%` density, 10 grounded motions + selection sweep); build frameless Chrome-tab titlebar, Left Sidebar, `Standard \| PRO` shell, and `Appearance / Interface Settings` | TypeScript strict build + live preview verification in both Dark & Light modes |
| **M3.3 · Native Chat, Review & PRO Editor** | Wire `DataWitty` streaming chat ("左你右我", Model-Based GIF avatars, 3-turn instant window + scroll pagination, lazy `A → B` switch), Shiki Diff + Markdown Doc Review (`Approve` collapse), and PRO CodeMirror 6 direct-edit + `Ask Iris` selection pill | End-to-end streaming, model switch, doc render, and scoped PRO save tests |
| **M3.4 · AAF v1 Stage, Org Tree & Providers** | Wire Right `Team` panel (double-buffered AAF Live Stage, `AnimatedBeam` Org Tree, `Swap Pack` Image/Video/Voice uploader + `.zip` drag-drop) + full native Providers/ACP management UI (BYOK, ChatGPT OAuth, Grok, Antigravity/Devin/Factory) | Live Windows Wails v3 native app test (`-tags desktop`) + green GitHub Actions `Go CI` |

---

## 7. Security & Boundary Checklist

- **Workspace Path Confinement**: `WorkspaceService` resolves symlinks (`filepath.EvalSymlinks`) and enforces strict prefix containment within mounted project directories in `workspace.json` — zero arbitrary disk reads/writes from WebView.
- **AAF Asset Safety**: `/aaf/*` handler validates `pack_id` against `^[a-z0-9][a-z0-9_-]{0,47}$`, rejects `..` and symlinks escaping `<DataRoot>/avatar/`, and serves media with `X-Content-Type-Options: nosniff`.
- **Zero Secret Leakage**: `ProviderService` never returns plaintext API keys or OAuth tokens to the frontend WebView; only masked key-slot indicators (`••••1234`) and status flags cross the Wails IPC boundary.
- **Frozen `temp/` & Untouched Sibling Repo**: Zero edits to `temp/` or `../WittyCode`; all tests run against isolated `t.TempDir()`.
