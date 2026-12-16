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
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"wittycode/core"
)

// region Constants ---------------------------------------------------------

// Media URL route prefixes mapped exclusively to confined local cache directories.
// 映射到本机壁纸与头像缓存目录的唯一路由前缀常量。
const (
	wallpaperURLPrefix = "/wallpaper/"
	avatarURLPrefix    = "/avatar/"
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

		if distFS == nil || staticHandler == nil {
			http.NotFound(w, r)
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" {
			cleanPath = "index.html"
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
				w.Header().Set("X-Content-Type-Options", "nosniff")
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

//endregion -----------------------------------------------------------------
