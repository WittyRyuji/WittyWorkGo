/*
    WITTYCODE APPLICATION

	Zero-copy HTTP AssetHandler serving confined /wallpaper/* media and embedded frontend dist files

    File    : desktop/assets.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/15 - 20:45
	Note	: Prevents Base64 wallpaper bloat across IPC; strictly blocks path traversal and sets X-Content-Type-Options: nosniff.
*/

package desktop

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/desktop/aaf"
)

// region Embedded Frontend Locale Catalogs ---------------------------------

// embeddedLocaleFS embeds the canonical Desktop frontend Markdown catalogs from desktop/ui/locale/*.md.
// embeddedLocaleFS 在编译期从前端目录 desktop/ui/locale/*.md 内嵌桌面端多语言词表唯一真源。
//
//go:embed ui/locale/*.md
var embeddedLocaleFS embed.FS

// NewLocaleRouter builds a locale.Router with SurfaceDesktop mounted directly from desktop/ui/locale/*.md.
// NewLocaleRouter 构造本地化路由器，并将 SurfaceDesktop 直接挂载到前端目录 desktop/ui/locale/*.md 的词表真源。
func NewLocaleRouter(defaultLang string) (*locale.Router, error) {
	router, err := locale.NewRouter(defaultLang)
	if err != nil {
		return nil, err
	}
	if err := router.MountSurfaceFS(locale.SurfaceDesktop, embeddedLocaleFS, "ui/locale"); err != nil {
		return nil, fmt.Errorf("mount desktop/ui/locale catalogs: %w", err)
	}
	router.SetLanguage(defaultLang)
	return router, nil
}

//endregion -----------------------------------------------------------------

// region Constants ---------------------------------------------------------

// Media URL route prefixes mapped exclusively to confined local cache directories.
// 映射到本机壁纸、头像缓存目录及 AAF 形象包头像的唯一路由前缀常量。
const (
	wallpaperURLPrefix = "/wallpaper/"
	avatarURLPrefix    = "/avatar/"
	aafPackURLPrefix   = "/aaf-pack/"
	desktopCSPHeader   = "default-src 'self' wails: http://wails.localhost https://wails.localhost; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: http://127.0.0.1:* http://localhost:* http://wails.localhost https://wails.localhost https:; media-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' http://127.0.0.1:* http://localhost:* http://wails.localhost https://wails.localhost ws://127.0.0.1:* ws://localhost:*; frame-src 'self' data: blob:; object-src 'none'; base-uri 'none'; form-action 'none'"
)

//endregion -----------------------------------------------------------------
// region AssetHandler ------------------------------------------------------

// NewAssetHandler creates an http.Handler serving /wallpaper/* safely and falling back to embedded SPA distFS.
// NewAssetHandler 构造兼具 /wallpaper/* 越界隔离服务与嵌入式 SPA 静态资源回退的 HTTP 处理器。
func NewAssetHandler(local *core.DataLocal, distFS fs.FS) http.Handler {
	var staticHandler http.Handler
	if distFS != nil {
		staticHandler = http.FileServer(http.FS(distFS))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		reqPath := "/" + strings.TrimLeft(r.URL.Path, "/")
		if strings.HasPrefix(reqPath, wallpaperURLPrefix) {
			serveConfinedMedia(w, r, local, "wallpaper", strings.TrimPrefix(reqPath, wallpaperURLPrefix))
			return
		}
		if strings.HasPrefix(reqPath, avatarURLPrefix) {
			serveConfinedMedia(w, r, local, "avatar", strings.TrimPrefix(reqPath, avatarURLPrefix))
			return
		}
		if strings.HasPrefix(reqPath, aafPackURLPrefix) {
			serveAAFPackAvatar(w, r, local, strings.TrimPrefix(reqPath, aafPackURLPrefix))
			return
		}

		if distFS == nil || staticHandler == nil {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" {
			cleanPath = "index.html"
		}
		if strings.EqualFold(path.Ext(cleanPath), ".html") {
			w.Header().Set("Content-Security-Policy", desktopCSPHeader)
		}
		if f, err := distFS.Open(cleanPath); err == nil {
			_ = f.Close()
			staticHandler.ServeHTTP(w, r)
			return
		}

		// SPA fallback to index.html for client-side routes without file extensions.
		if !strings.Contains(path.Base(cleanPath), ".") {
			if raw, err := fs.ReadFile(distFS, "index.html"); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Security-Policy", desktopCSPHeader)
				_, _ = w.Write(raw)
				return
			}
		}
		http.NotFound(w, r)
	})
}

// serveConfinedMedia streams one validated single-segment image file strictly inside <DataRoot>/cache/<subdir>/.
// serveConfinedMedia 严格校验单段文件名与符号链接边界后，从本机缓存子目录零拷贝返回图片或 GIF 内容。
func serveConfinedMedia(w http.ResponseWriter, r *http.Request, local *core.DataLocal, subdir, name string) {
	if local == nil {
		http.NotFound(w, r)
		return
	}
	if !isSafeWallpaperFilename(name) {
		http.Error(w, "invalid media path", http.StatusBadRequest)
		return
	}

	mediaRoot := filepath.Clean(local.CacheWallpaperDir())
	if subdir == "avatar" {
		mediaRoot = filepath.Clean(local.CacheAvatarDir())
	}
	if realRoot, err := filepath.EvalSymlinks(mediaRoot); err == nil {
		mediaRoot = filepath.Clean(realRoot)
	}
	candidate := filepath.Join(mediaRoot, name)
	realTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rel, err := filepath.Rel(mediaRoot, filepath.Clean(realTarget))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	info, err := os.Stat(realTarget)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, realTarget)
}

// isSafeWallpaperFilename validates a single-segment wallpaper filename with an allowlisted raster extension.
// isSafeWallpaperFilename 校验壁纸文件名不含路径分隔符或上级跳转且具备允许的图片扩展名。
func isSafeWallpaperFilename(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".gif"
}

// serveAAFPackAvatar streams a locally installed AAF pack's preview portrait from /aaf-pack/<packId>/avatar with strict confinement.
// serveAAFPackAvatar 为 /aaf-pack/<packId>/avatar 路由安全返回本机已安装 AAF 形象包的预览头像，自动兼容用户自定义的 AAF 目录并严防路径穿越。
func serveAAFPackAvatar(w http.ResponseWriter, r *http.Request, local *core.DataLocal, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "avatar" {
		http.NotFound(w, r)
		return
	}
	baseDir := aaf.DefaultBaseDir()
	if local != nil {
		if enabled, mode, customPath := loadInitialAAFPrefs(local); enabled && strings.EqualFold(strings.TrimSpace(mode), "custom") && strings.TrimSpace(customPath) != "" {
			cleaned := filepath.Clean(strings.TrimSpace(customPath))
			if info, err := os.Stat(cleaned); err == nil && !info.IsDir() {
				cleaned = filepath.Dir(cleaned)
			} else if strings.EqualFold(filepath.Ext(cleaned), ".json") {
				cleaned = filepath.Dir(cleaned)
			}
			baseDir = cleaned
		}
	}
	target, ok := aaf.ResolveLocalPackAvatar(baseDir, parts[0])
	if !ok && baseDir != aaf.DefaultBaseDir() {
		target, ok = aaf.ResolveLocalPackAvatar(aaf.DefaultBaseDir(), parts[0])
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, target)
}

//endregion -----------------------------------------------------------------
