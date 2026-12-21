/*
    WITTYCODE APPLICATION

	Main Application Entrance

    File    : main.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 16:30
	Note	: Go primary host assembling core/provider Switcher + temporary Python Strangler-Fig bridge (package temp).
*/

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"wittycode/core"
	"wittycode/core/locale"
	"wittycode/core/provider"
	"wittycode/core/provider/acp"
	"wittycode/core/provider/api"
	"wittycode/core/provider/gpt"
	"wittycode/core/provider/grok"
	"wittycode/desktop"
	"wittycode/desktop/devapi"
	"wittycode/temp"
)

// region Structs -----------------------------------------------------------

// cliOptions holds the parsed startup mode, native desktop flags, and legacy fallback configuration.
// cliOptions 保存命令行解析后的启动模式、原生桌面壳参数及旧版回退配置。
type cliOptions struct {
	serviceMode   bool
	legacyMode    bool
	dataDir       string
	desktopAPIURL string
	config        temp.Config
}

// multiStringFlag collects repeatable CLI flags such as --project.
// multiStringFlag 收集可重复出现的命令行参数（例如多个 --project）。
type multiStringFlag []string

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// String formats collected values for flag usage output.
// String 将收集到的重复参数格式化为逗号分隔文本。
func (m *multiStringFlag) String() string {
	return strings.Join(*m, ",")
}

// Set appends one flag occurrence to the slice.
// Set 追加单个命令行参数值到切片中。
func (m *multiStringFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// parseArgs parses launcher flags and Electron's "-B -m desktop.ui.service_entry" compatibility flags.
// parseArgs 解析启动器参数并兼容 Electron 拉起后端时传入的 "-B -m desktop.ui.service_entry"。
func parseArgs(args []string, stderr io.Writer) (cliOptions, error) {
	fs := flag.NewFlagSet("wittycode", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var opts cliOptions
	var pyNoCache bool
	var pyModule string
	var projects multiStringFlag

	// Electron invokes --python with "-B -m desktop.ui.service_entry ...".
	fs.BoolVar(&pyNoCache, "B", false, "ignore Python bytecode flag (Electron compatibility)")
	fs.StringVar(&pyModule, "m", "", "Python module entry (desktop.ui.service_entry activates service mode)")

	// Native Phase 3 Wails v3 desktop and development loopback bridge flags.
	fs.BoolVar(&opts.legacyMode, "legacy", false, "force launching the frozen legacy Electron + Python shell")
	fs.StringVar(&opts.dataDir, "data-dir", "", "override DataLocal root directory for native desktop mode")
	fs.StringVar(&opts.desktopAPIURL, "desktop-api", "", "run development-only loopback HTTP/SSE desktop bridge on host:port (e.g. 127.0.0.1:18473)")

	// Native Go host and temporary Python bridge flags.
	fs.BoolVar(&opts.serviceMode, "service", false, "run as Electron stdio frame service directly")
	fs.StringVar(&opts.config.LegacyRoot, "legacy-root", "", "path to legacy Python WittyCode checkout (or WITTYCODE_LEGACY_ROOT)")
	fs.StringVar(&opts.config.PythonExe, "python", "", "path to Python executable for temp sidecar (or WITTYCODE_LEGACY_PYTHON)")
	fs.StringVar(&opts.config.SettingsPath, "settings", "", "path to settings.json (or WITTYCODE_SETTINGS)")
	fs.Var(&projects, "project", "project directory to include at startup (repeatable)")
	fs.StringVar(&opts.config.PageFile, "page", "", "path to built desktop/ui_dist/index.html")
	fs.BoolVar(&opts.config.Preview, "preview", false, "launch Electron design preview without backend")
	fs.BoolVar(&opts.config.Debug, "debug", false, "enable verbose diagnostic logging on stderr")

	if err := fs.Parse(args); err != nil {
		return cliOptions{}, err
	}

	opts.config.Projects = projects
	if pyModule == "" {
		return opts, nil
	}
	if pyModule != "desktop.ui.service_entry" {
		return opts, locale.NewError(locale.SurfaceCLI, "cli.args.unsupported_module", locale.NewArg("target", pyModule))
	}

	opts.serviceMode = true
	return opts, nil
}

// resolveProfileDir determines the profile directory holding models.json, master.key, and OAuth accounts.
// resolveProfileDir 按 --settings / WITTYCODE_SETTINGS / OS 用户配置目录顺序定位 WittyCode 配置根目录。
func resolveProfileDir(settingsPath string) string {
	candidate := strings.TrimSpace(settingsPath)
	if candidate == "" {
		candidate = strings.TrimSpace(os.Getenv(temp.EnvSettings))
	}
	if candidate != "" {
		if abs, err := filepath.Abs(candidate); err == nil {
			return filepath.Dir(abs)
		}
		return filepath.Dir(candidate)
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "WittyCode")
	}
	return ""
}

// resolveCLICredentialRoot picks one unified credential directory matching desktop D7 rules so CLI and Desktop share master.key and auth files without splitting.
// resolveCLICredentialRoot 按与桌面端一致的 D7 规则统一决策凭据根目录（历史根目录或锁定 auth/），避免 master.key 与 models.json/grok.json 跨目录分裂。
func resolveCLICredentialRoot(local *core.DataLocal, profileDir string) string {
	if local == nil {
		return profileDir
	}
	authDir := local.AuthDir()
	if _, err := os.Stat(filepath.Join(authDir, "master.key")); err == nil {
		return authDir
	}
	root := local.Root()
	for _, legacyName := range []string{"master.key", "models.json", "providers.json", "grok.json", "chatgpt"} {
		if _, err := os.Stat(filepath.Join(root, legacyName)); err == nil {
			return root
		}
	}
	return authDir
}

// buildProviderBundle assembles the Go core/provider Switcher and its concrete backends.
// buildProviderBundle 装配完整的 Go core/provider Switcher 及 api、gpt、grok、acp 具体后端实例。
func buildProviderBundle(profileDir string, logger *log.Logger) (temp.ProviderBundle, func()) {
	proxyFn := provider.SystemProxyFunc()
	var local *core.DataLocal
	if profileDir != "" {
		if dl, dlErr := core.NewDataLocal(profileDir); dlErr == nil {
			local = dl
			if coreSet, sErr := core.LoadSettings(dl.SettingsFile()); sErr == nil && strings.TrimSpace(coreSet.Proxy) != "" {
				proxyFn = provider.ProxyFuncFromSetting(coreSet.Proxy)
			}
		}
	}
	credRoot := resolveCLICredentialRoot(local, profileDir)

	var box *provider.SecretBox
	if credRoot != "" {
		var err error
		box, err = provider.NewSecretBox(credRoot)
		if err != nil && logger != nil {
			logger.Printf("warning: secret box unavailable in %s: %v", credRoot, err)
		}
	}
	httpClient := provider.NewHTTPClient(provider.HTTPConfig{
		Proxy: proxyFn,
	})

	modelsFile := ""
	sidecarFile := ""
	gptDir := ""
	grokFile := ""
	specCacheFile := ""
	specSourceURL := ""
	acpSessionsFile := ""
	if credRoot != "" {
		modelsFile = filepath.Join(credRoot, "models.json")
		sidecarFile = filepath.Join(credRoot, "providers.json")
		gptDir = filepath.Join(credRoot, "chatgpt")
		grokFile = filepath.Join(credRoot, "grok.json")
		if local != nil && credRoot == local.AuthDir() {
			canonicalGPT := local.AuthGPTDir()
			if _, err := os.Stat(canonicalGPT); err == nil {
				gptDir = canonicalGPT
			} else if _, legErr := os.Stat(gptDir); errors.Is(legErr, os.ErrNotExist) {
				gptDir = canonicalGPT
			}
			grokFile = local.AuthGrokFile()
		}
	}
	if profileDir != "" {
		if local != nil {
			acpSessionsFile = local.CacheACPSessionsFile()
			specCacheFile = local.CacheModelSpecFile()
		} else {
			specCacheFile = filepath.Join(profileDir, "model-specs-cache.json")
		}
		_, _, _ = provider.LoadSpecCache(specCacheFile)
		if strings.TrimSpace(os.Getenv("WITTYCODE_OFFLINE")) != "1" {
			specSourceURL = provider.DefaultRemoteSpecsURL
		}
	}

	apiBackend := api.New(api.Config{
		ModelsFile:  modelsFile,
		SidecarFile: sidecarFile,
		HTTP:        httpClient,
		SecretBox:   box,
	})
	gptBackend := gpt.New(gpt.Config{
		StoreDir:  gptDir,
		HTTP:      httpClient,
		SecretBox: box,
	})
	grokBackend := grok.New(grok.Config{
		StoreFile: grokFile,
		HTTP:      httpClient,
		SecretBox: box,
	})
	acpBackend := acp.New(acp.Config{
		RemoteSessionFile: acpSessionsFile,
	})

	switcher := provider.NewSwitcher()
	switcher.RegisterStream(string(provider.BackendAPI), apiBackend)
	switcher.RegisterStream(string(provider.BackendGPT), gptBackend)
	switcher.RegisterStream("chatgpt", gptBackend)
	switcher.RegisterStream(string(provider.BackendGrok), grokBackend)
	switcher.RegisterAgent(string(provider.BackendACP), acpBackend)

	cleanup := func() {
		if box != nil {
			box.Close()
		}
	}
	return temp.ProviderBundle{
		Switcher:      switcher,
		API:           apiBackend,
		GPT:           gptBackend,
		Grok:          grokBackend,
		ACP:           acpBackend,
		HTTP:          httpClient,
		ProfileDir:    profileDir,
		SpecCachePath: specCacheFile,
		SpecSourceURL: specSourceURL,
	}, cleanup
}

// registerMigratedHandlers attaches Go-migrated core/provider Switcher and settings RPCs onto Bridge.
// When migration finishes and Wails replaces Electron, delete package temp and this hook.
// registerMigratedHandlers 将已迁移到 Go 的 core/provider 全家桶挂载到临时桥接层，待 Wails 替换后整体移除。
func registerMigratedHandlers(bridge *temp.Bridge, cfg temp.Config, logger *log.Logger) func() {
	profileDir := resolveProfileDir(cfg.SettingsPath)
	bundle, cleanup := buildProviderBundle(profileDir, logger)
	bundle.Locale = bridge.Locale()
	bundle.SettingsPath = cfg.SettingsPath
	temp.MountProviderHost(bridge, bundle)
	return cleanup
}

// run executes either the Electron launcher or the stdio backend host and returns the process exit code.
// run 根据参数决定启动 Electron 桌面壳还是 stdio 后端宿主，并返回进程退出码。
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	router := locale.MustNewRouter(locale.BaseLanguage)

	opts, err := parseArgs(args, stderr)
	router.SetLanguage(temp.ResolveLanguage(opts.config.SettingsPath))
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "wittycode: %s\n", router.FormatError(err))
		return 2
	}

	opts.config.Locale = router

	// Diagnostics must never touch stdout because Electron reserves stdout for binary frames.
	logger := log.New(stderr, "[wittycode-go] ", log.LstdFlags)
	opts.config.Stderr = stderr

	if opts.serviceMode {
		return runService(ctx, opts.config, stdin, stdout, logger)
	}
	if strings.TrimSpace(opts.desktopAPIURL) != "" {
		return runDesktopDevAPI(ctx, opts, logger, stderr)
	}
	if !opts.legacyMode && desktop.NativeSupported() {
		return runNativeDesktop(ctx, opts, stderr)
	}
	return runLauncher(ctx, opts.config, router, stderr)
}

// runNativeDesktop starts the compiled Windows CGO_ENABLED=0 Wails v3 desktop application.
// runNativeDesktop 启动编入 Windows CGO_ENABLED=0 原生 Wails v3 壳的桌面主程序。
func runNativeDesktop(ctx context.Context, opts cliOptions, stderr io.Writer) int {
	dataRoot := strings.TrimSpace(opts.dataDir)
	if dataRoot == "" && strings.TrimSpace(opts.config.SettingsPath) != "" {
		dataRoot = resolveProfileDir(opts.config.SettingsPath)
	}
	err := desktop.Launch(ctx, desktop.LaunchConfig{
		DataRoot:   dataRoot,
		AppVersion: "0.1.0-phase3.5",
		Debug:      opts.config.Debug,
		HTTPConfig: provider.HTTPConfig{Proxy: provider.SystemProxyFunc()},
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(stderr, "wittycode desktop: %v\n", err)
		return 1
	}
	return 0
}

// runDesktopDevAPI starts the development-only loopback JSON-RPC + SSE server for Vite HMR testing.
// runDesktopDevAPI 启动开发期专用本机环回 JSON-RPC + SSE 服务供前端热更新联调。
func runDesktopDevAPI(ctx context.Context, opts cliOptions, logger *log.Logger, stderr io.Writer) int {
	dataRoot := strings.TrimSpace(opts.dataDir)
	if dataRoot == "" && strings.TrimSpace(opts.config.SettingsPath) != "" {
		dataRoot = resolveProfileDir(opts.config.SettingsPath)
	}
	err := devapi.ServeWithReady(ctx, opts.desktopAPIURL, desktop.LaunchConfig{
		DataRoot:   dataRoot,
		AppVersion: "0.1.0-phase3.5-dev",
		Debug:      opts.config.Debug,
		HTTPConfig: provider.HTTPConfig{Proxy: provider.SystemProxyFunc()},
	}, func(boundAddr, token string) {
		logger.Printf("desktop dev API listening on http://%s (token=%s)", boundAddr, token)
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(stderr, "wittycode desktop-api: %v\n", err)
		return 1
	}
	return 0
}

// runService starts the Go stdio service host with core/provider mounted and proxies remaining RPCs to Python.
// runService 启动已挂载 Go core/provider 的 stdio 宿主服务，并将其余未迁移 RPC 透传给 Python。
func runService(ctx context.Context, cfg temp.Config, stdin io.Reader, stdout io.Writer, logger *log.Logger) int {
	bridge := temp.NewBridge(cfg)
	cleanup := registerMigratedHandlers(bridge, cfg, logger)
	defer cleanup()

	if cfg.Debug {
		logger.Printf("starting Go stdio service host (core/provider mounted + temp python bridge)")
	}
	if err := bridge.Serve(ctx, stdin, stdout); err != nil {
		if !errors.Is(err, context.Canceled) {
			logger.Printf("service exited: %v", err)
			return 1
		}
	}
	return 0
}

// runLauncher boots the legacy Electron window pointing --python back at this Go executable.
// runLauncher 启动旧版 Electron 壳进程，并将 --python 指向当前 Go 可执行文件。
func runLauncher(ctx context.Context, cfg temp.Config, router *locale.Router, stderr io.Writer) int {
	code, err := temp.LaunchElectron(ctx, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "wittycode: %s\n", router.FormatError(err))
		return 1
	}
	return code
}

// main is the executable entrypoint wiring OS interrupt signals into run.
// main 是程序入口，负责接管系统中断信号并调用 run。
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

//endregion -----------------------------------------------------------------
