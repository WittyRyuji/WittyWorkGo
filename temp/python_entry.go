/*
    WITTYCODE APPLICATION

	Legacy Electron host launcher and temporary Python sidecar lifecycle

    File    : temp/python_entry.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/11 - 11:34
	Note	: Resolves legacy WittyCode paths and spawns the temporary Python sidecar without modifying the legacy repo.
*/

package temp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// region Constants ---------------------------------------------------------

const (
	// EnvLegacyRoot points to the legacy Python WittyCode checkout directory.
	EnvLegacyRoot = "WITTYCODE_LEGACY_ROOT"
	// EnvLegacyPython overrides the Python executable used for the temporary sidecar.
	EnvLegacyPython = "WITTYCODE_LEGACY_PYTHON"
	// EnvSettings mirrors WittyCode's settings override environment variable.
	EnvSettings = "WITTYCODE_SETTINGS"
	// EnvBridgeURL exposes the Go loopback callback base URL to the Python sidecar.
	EnvBridgeURL = "WITTYCODE_GO_BRIDGE_URL"
	// EnvBridgeToken exposes the per-process Bearer token for Go loopback callbacks.
	EnvBridgeToken = "WITTYCODE_GO_BRIDGE_TOKEN"
)

// bootstrapScript starts the unmodified legacy desktop.ui.service_entry inside the
// Go-managed Python sidecar and installs an in-memory Strangler-Fig hook routing
// ApiBackend.stream through Go's core/provider Switcher over the loopback bridge.
// bootstrapScript 在 Go 托管的 Python 侧车中启动未修改的旧版 service_entry，并在内存中将
// ApiBackend.stream 拦截转发至 Go 版 core/provider Switcher（零改动旧版 Python 仓库）。
const bootstrapScript = `
import asyncio
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.request
import weakref

legacy_root = os.environ.get("WITTYCODE_LEGACY_ROOT", "").strip()
if legacy_root and legacy_root not in sys.path:
    sys.path.insert(0, legacy_root)


def _install_go_provider_hook():
    bridge_url = os.environ.get("WITTYCODE_GO_BRIDGE_URL", "").strip().rstrip("/")
    bridge_token = os.environ.get("WITTYCODE_GO_BRIDGE_TOKEN", "").strip()
    if not bridge_url or not bridge_token:
        return
    if os.environ.get("WITTYCODE_GO_PROVIDER_HOOK", "1").strip() == "0":
        return

    _cache_lock = threading.Lock()
    _catalog_cache = {"at": 0.0, "data": None, "version": None}
    _watched_menus = []

    def _go_get_json(path, timeout=15):
        req = urllib.request.Request(
            bridge_url + path,
            headers={"Authorization": "Bearer " + bridge_token, "Accept": "application/json"},
            method="GET",
        )
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8", errors="replace"))

    def _go_post_json(path, payload, timeout=5):
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        req = urllib.request.Request(
            bridge_url + path,
            data=body,
            headers={
                "Authorization": "Bearer " + bridge_token,
                "Content-Type": "application/json",
                "Accept": "application/json",
            },
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8", errors="replace"))

    def _enrich_factory_rows(rows):
        if not rows:
            return rows
        queries = []
        for row in rows:
            if not isinstance(row, dict) or row.get("contextWindow"):
                continue
            rid = str(row.get("id") or "").strip()
            mid = str(row.get("modelId") or "").strip()
            if rid or mid:
                queries.append({"id": rid or mid, "modelId": mid})
        if not queries:
            return rows
        try:
            res = _go_post_json("/v1/provider/enrich-windows", {"models": queries}, timeout=5)
            windows = res.get("windows") if isinstance(res, dict) else None
            if isinstance(windows, dict) and windows:
                for row in rows:
                    if not isinstance(row, dict) or row.get("contextWindow"):
                        continue
                    rid = str(row.get("id") or "").strip()
                    mid = str(row.get("modelId") or "").strip()
                    win = int(windows.get(rid) or windows.get(mid) or 0)
                    if win > 0:
                        row["contextWindow"] = win
        except Exception:
            pass
        return rows

    def _lookup_go_window(model_id):
        key = str(model_id or "").strip()
        if not key or key.lower() == "auto":
            return 0
        try:
            res = _go_post_json("/v1/provider/enrich-windows", {"models": [{"id": key, "modelId": key}]}, timeout=4)
            windows = res.get("windows") if isinstance(res, dict) else None
            if isinstance(windows, dict):
                return int(windows.get(key) or 0)
        except Exception:
            pass
        return 0

    def _invalidate_go_catalog():
        with _cache_lock:
            _catalog_cache["at"] = 0.0
            _catalog_cache["data"] = None

    def _fetch_go_local_catalog(force=False):
        now = time.monotonic()
        with _cache_lock:
            cached = _catalog_cache["data"]
            if not force and cached is not None and (now - _catalog_cache["at"]) < 1.5:
                return cached
        data = _go_get_json("/v1/provider/models?scope=local", timeout=5)
        if not isinstance(data, dict):
            return None
        with _cache_lock:
            _catalog_cache["at"] = time.monotonic()
            _catalog_cache["data"] = data
            if "version" in data:
                _catalog_cache["version"] = data["version"]
        return data

    def _fetch_go_gpt_catalog():
        data = _go_get_json("/v1/provider/models?scope=gpt", timeout=15)
        if not isinstance(data, dict):
            return None
        if "version" in data:
            with _cache_lock:
                _catalog_cache["version"] = data["version"]
        return data

    def _go_plan_models_from(data):
        from core.provider.openai.models import ChatGPTModel

        out = []
        seen = set()
        for row in data.get("models") or ():
            if not isinstance(row, dict) or row.get("Kind") != "gpt":
                continue
            native = str(row.get("NativeID") or "").strip()
            if not native or native in seen:
                continue
            seen.add(native)
            caps = row.get("Caps") or {}
            efforts = tuple(str(e).strip() for e in (caps.get("Efforts") or ()) if str(e).strip())
            default_effort = str(caps.get("DefaultEffort") or "").strip()
            window = int(caps.get("ContextWindow") or 0) or None
            out.append(
                ChatGPTModel(
                    id=native,
                    display_name=str(row.get("DisplayName") or native),
                    efforts=efforts,
                    default_effort=default_effort,
                    context_window=window,
                    supports_images=bool(caps.get("Images", True)),
                )
            )
        return out

    def _go_grok_specs_from(data):
        from core.provider.api.entries import ApiModelSpec, _NO_KEY
        from core.provider.grok import PREFIX as GROK_PREFIX, PROVIDER_ID as GROK_PROVIDER_ID, SUBSCRIPTION_URL

        grok_view = data.get("grok") or {}
        if grok_view.get("auth") != "signed-in":
            return []
        out = []
        seen = set()
        for row in data.get("models") or ():
            if not isinstance(row, dict) or row.get("Kind") != "grok":
                continue
            native = str(row.get("NativeID") or "").strip()
            if not native or native in seen:
                continue
            seen.add(native)
            caps = row.get("Caps") or {}
            efforts = tuple(str(e).strip() for e in (caps.get("Efforts") or ()) if str(e).strip())
            default_effort = str(caps.get("DefaultEffort") or "").strip()
            window = int(caps.get("ContextWindow") or 0) or 128000
            max_out = int(caps.get("MaxOutput") or 0) or None
            out.append(
                ApiModelSpec(
                    id=GROK_PREFIX + native,
                    native=native,
                    display=str(row.get("DisplayName") or native),
                    provider_id=GROK_PROVIDER_ID,
                    provider_name="Grok 订阅",
                    kind="openai",
                    base_url=SUBSCRIPTION_URL,
                    window=window,
                    max_output=max_out,
                    reasoning=default_effort,
                    images=bool(caps.get("Images", True)),
                    bearer=False,
                    headers=(),
                    extra_args={},
                    key=_NO_KEY,
                    supported_efforts=efforts,
                )
            )
        return out

    def _go_api_specs_from(data):
        from core.provider.api.entries import ApiModelSpec, _NO_KEY
        from core.provider.grok import PREFIX as GROK_PREFIX

        out = []
        seen = set()
        for row in data.get("models") or ():
            if not isinstance(row, dict) or row.get("Kind") != "api":
                continue
            model_id = str(row.get("ID") or "").strip()
            native = str(row.get("NativeID") or "").strip()
            prov_id = str(row.get("ProviderID") or "").strip()
            if not model_id or not native or not prov_id or model_id.startswith(GROK_PREFIX) or model_id in seen:
                continue
            seen.add(model_id)
            caps = row.get("Caps") or {}
            efforts = tuple(str(e).strip() for e in (caps.get("Efforts") or ()) if str(e).strip())
            default_effort = str(caps.get("DefaultEffort") or "").strip()
            window = int(caps.get("ContextWindow") or 0) or None
            max_out = int(caps.get("MaxOutput") or 0) or None
            out.append(
                ApiModelSpec(
                    id=model_id,
                    native=native,
                    display=str(row.get("DisplayName") or native),
                    provider_id=prov_id,
                    provider_name=str(row.get("ProviderName") or prov_id),
                    kind="generic-chat-completion-api",
                    base_url="",
                    window=window,
                    max_output=max_out,
                    reasoning=default_effort,
                    images=bool(caps.get("Images", False)),
                    bearer=False,
                    headers=(),
                    extra_args={},
                    key=_NO_KEY,
                    supported_efforts=efforts if efforts else None,
                )
            )
        return out

    def _go_acp_specs_from(data):
        from core.provider.api.entries import ApiModelSpec, _NO_KEY

        ag = data.get("antigravity") or {}
        if ag.get("cli") != "found" or not ag.get("enabled"):
            return []
        out = []
        seen = set()
        for row in data.get("models") or ():
            if not isinstance(row, dict) or row.get("Kind") != "acp":
                continue
            prov_id = str(row.get("ProviderID") or "").strip()
            if prov_id != "acp:antigravity":
                continue
            native = str(row.get("NativeID") or "antigravity").strip() or "antigravity"
            page_id = "api:antigravity:" + native
            if page_id in seen:
                continue
            seen.add(page_id)
            caps = row.get("Caps") or {}
            efforts = tuple(str(e).strip() for e in (caps.get("Efforts") or ()) if str(e).strip())
            default_effort = str(caps.get("DefaultEffort") or "").strip()
            window = int(caps.get("ContextWindow") or 0) or 1048576
            max_out = int(caps.get("MaxOutput") or 0) or None
            out.append(
                ApiModelSpec(
                    id=page_id,
                    native=native,
                    display=str(row.get("DisplayName") or "Antigravity ACP"),
                    provider_id="antigravity",
                    provider_name="Antigravity (ACP)",
                    kind="generic-chat-completion-api",
                    base_url="",
                    window=window,
                    max_output=max_out,
                    reasoning=default_effort,
                    images=bool(caps.get("Images", True)),
                    bearer=False,
                    headers=(),
                    extra_args={},
                    key=_NO_KEY,
                    supported_efforts=efforts if efforts else None,
                )
            )
        return out

    # Enrich Factory Droid model context windows from Go's synced model spec catalog (droid.list_models omits contextWindow).
    try:
        from core.provider.factory import FactoryDirectory

        _orig_factory_refresh = FactoryDirectory.refresh
        _orig_factory_model_info = FactoryDirectory.model_info

        async def _go_factory_refresh(self, root, connect):
            rows = await _orig_factory_refresh(self, root, connect)
            await asyncio.to_thread(_enrich_factory_rows, self._models)
            by_id = {r.get("id"): r.get("contextWindow") for r in self._models if isinstance(r, dict) and r.get("contextWindow")}
            for row in rows:
                if isinstance(row, dict) and not row.get("contextWindow"):
                    win = by_id.get(row.get("id"))
                    if win:
                        row["contextWindow"] = win
            return rows

        def _go_factory_model_info(self, model):
            info = _orig_factory_model_info(self, model)
            if isinstance(info, dict) and info.get("id") and not info.get("contextWindow"):
                _enrich_factory_rows([info])
            return info

        FactoryDirectory.refresh = _go_factory_refresh
        FactoryDirectory.model_info = _go_factory_model_info
    except ImportError:
        pass

    try:
        from core.provider.factory_session import FactoryController
        from core.session.context import ContextState

        _orig_factory_learn = FactoryController._learn
        _orig_factory_open = FactoryController.open

        def _sync_factory_context_window(ctrl):
            mid = str(getattr(ctrl, "model", "") or "").strip()
            if not mid:
                return
            win = int(ctrl.manager.model_window(mid) or 0)
            if not win:
                win = _lookup_go_window(mid)
            if win > 0:
                cur = getattr(ctrl, "context", None)
                if getattr(cur, "window", None) != win or getattr(cur, "model", "") != mid:
                    ctrl.context = ContextState(
                        used=getattr(cur, "used", None),
                        window=win,
                        model=mid,
                        compacted=bool(getattr(cur, "compacted", False)),
                    )

        def _go_factory_learn(self, settings):
            _orig_factory_learn(self, settings)
            _sync_factory_context_window(self)

        async def _go_factory_open(self, resume=False):
            await _orig_factory_open(self, resume=resume)
            await asyncio.to_thread(_sync_factory_context_window, self)
            if getattr(self.context, "window", None):
                self._changed("state")

        FactoryController._learn = _go_factory_learn
        FactoryController.open = _go_factory_open
    except ImportError:
        pass

    try:
        from desktop.setting.catalog import Catalog

        _orig_from_items = Catalog.from_items

        @classmethod
        def _go_catalog_from_items(cls, items):
            cat = _orig_from_items.__func__(cls, items)
            missing = []
            for item in cat.models:
                if item.get("source") == "factory" and not item.get("window"):
                    native = str(item.get("id") or "")
                    if native.startswith("factory:"):
                        native = native[len("factory:"):]
                    if native:
                        missing.append({"id": native, "modelId": native})
            if missing:
                try:
                    res = _go_post_json("/v1/provider/enrich-windows", {"models": missing}, timeout=4)
                    windows = res.get("windows") if isinstance(res, dict) else None
                    if isinstance(windows, dict) and windows:
                        for item in cat.models:
                            if item.get("source") == "factory" and not item.get("window"):
                                native = str(item.get("id") or "")
                                if native.startswith("factory:"):
                                    native = native[len("factory:"):]
                                win = int(windows.get(native) or 0)
                                if win > 0:
                                    item["window"] = win
                except Exception:
                    pass
            return cat

        Catalog.from_items = _go_catalog_from_items
    except ImportError:
        pass

    # Sync PlanSubscription.snapshot from Go so PlanPanel, require_ready(), and side_request all agree with Go auth.
    try:
        from core.provider.openai.subscription import PlanSubscription

        _orig_sub_snapshot = PlanSubscription.snapshot

        def _go_sub_snapshot(self):
            try:
                data = _go_get_json("/v1/provider/chatgpt", timeout=5)
                if isinstance(data, dict) and "auth" in data:
                    return data
            except Exception:
                pass
            return _orig_sub_snapshot(self)

        PlanSubscription.snapshot = _go_sub_snapshot
    except ImportError:
        pass

    # Sync PlanDirectory.list_models from Go core/provider/gpt so ChatGPT Plan models appear in ModelMenu and ModelVisibility.
    try:
        from core.provider.openai.directory import PlanDirectory

        _orig_plan_list_models = PlanDirectory.list_models

        async def _go_plan_list_models(self, *, refresh=False):
            try:
                data = await asyncio.to_thread(_fetch_go_gpt_catalog)
                if isinstance(data, dict):
                    models = _go_plan_models_from(data)
                    chatgpt_view = data.get("chatgpt") or {}
                    self._models = models
                    self._models_at = self._clock()
                    self._models_for = chatgpt_view.get("clientId") or ""
                    for m in models:
                        if m.context_window:
                            self.windows[m.id] = m.context_window
                    return list(models)
            except Exception:
                pass
            return await _orig_plan_list_models(self, refresh=refresh)

        PlanDirectory.list_models = _go_plan_list_models
    except ImportError:
        pass

    # Option 2: Fix legacy Python PlanPanel._view missing "available" + sync snapshot & account from Go.
    try:
        from desktop.setting.plan_panel import PlanPanel

        _orig_plan_view = PlanPanel._view
        _orig_plan_snapshot = PlanPanel.snapshot
        _orig_plan_account = PlanPanel.account

        def _fixed_plan_view(self, data):
            out = _orig_plan_view(self, data)
            out["available"] = self.plan is not None
            return out

        def _go_plan_snapshot(self):
            try:
                data = _go_get_json("/v1/provider/chatgpt", timeout=5)
                if isinstance(data, dict) and "auth" in data:
                    data["available"] = True
                    if "enabled" in data:
                        self.settings.chatgpt_enabled = bool(data["enabled"])
                    return data
            except Exception:
                pass
            return _orig_plan_snapshot(self)

        async def _go_plan_account(self, params):
            try:
                data = await asyncio.to_thread(_go_plan_snapshot, self)
                if isinstance(data, dict) and "auth" in data:
                    return data
            except Exception:
                pass
            return await _orig_plan_account(self, params)

        PlanPanel._view = _fixed_plan_view
        PlanPanel.snapshot = _go_plan_snapshot
        PlanPanel.account = _go_plan_account
    except ImportError:
        pass

    # Sync GrokSubscription specs & account from Go core/provider/grok + harden legacy _poll.
    try:
        from core.provider.grok import GrokError, GrokSubscription

        _orig_grok_specs = GrokSubscription.specs
        _orig_grok_account = GrokSubscription.account

        def _go_grok_specs(self):
            try:
                data = _fetch_go_local_catalog(False)
                if isinstance(data, dict) and isinstance(data.get("grok"), dict):
                    return _go_grok_specs_from(data)
            except Exception:
                pass
            return _orig_grok_specs(self)

        def _go_grok_account(self):
            try:
                data = _go_get_json("/v1/provider/grok", timeout=5)
                if isinstance(data, dict) and "auth" in data:
                    return data
            except Exception:
                pass
            return _orig_grok_account(self)

        async def _resilient_grok_poll(self, device_code, interval):
            from core.provider.grok import CLIENT_ID, DEVICE_GRANT, TOKEN_URL, _tokens
            net_errs = 0
            while True:
                await asyncio.sleep(interval)
                try:
                    status, data = await self._request(
                        TOKEN_URL,
                        form={
                            "grant_type": DEVICE_GRANT,
                            "client_id": CLIENT_ID,
                            "device_code": device_code,
                        },
                    )
                except GrokError:
                    net_errs += 1
                    if net_errs < 6:
                        continue
                    raise
                net_errs = 0
                if status == 200:
                    return _tokens(data)
                err_code = data.get("error")
                if err_code in ("authorization_pending", "slow_down"):
                    interval += 5 if err_code == "slow_down" else 0
                    continue
                if err_code == "expired_token":
                    raise TimeoutError
                if err_code == "access_denied":
                    raise GrokError("Grok 登录未授权。")
                raise GrokError(f"无法完成 Grok 设备授权（HTTP {status}）。")

        GrokSubscription.specs = _go_grok_specs
        GrokSubscription.account = _go_grok_account
        GrokSubscription._poll = _resilient_grok_poll
    except ImportError:
        pass

    # Sync ProviderStore.api_models & ProviderPanel.rows from Go core/provider/api so SecretBox & Gemini work end-to-end.
    try:
        from core.provider.api.store import ProviderStore

        _orig_store_api_models = ProviderStore.api_models

        def _go_store_api_models(self):
            try:
                data = _fetch_go_local_catalog(False)
                if isinstance(data, dict):
                    return _go_api_specs_from(data) + _go_acp_specs_from(data)
            except Exception:
                pass
            return _orig_store_api_models(self)

        ProviderStore.api_models = _go_store_api_models
    except ImportError:
        pass

    try:
        from desktop.setting.provider_panel import ProviderPanel

        _orig_rows = ProviderPanel.rows

        def _go_provider_rows(self):
            try:
                rows = _go_get_json("/v1/provider/providers", timeout=5)
                if isinstance(rows, list):
                    return rows
            except Exception:
                pass
            return _orig_rows(self)

        ProviderPanel.rows = _go_provider_rows
    except ImportError:
        pass

    # Keep ModelMenu synchronized whenever Go bumps catalogVersion (ChatGPT/Grok login, logout, enable, or provider save).
    try:
        from desktop.setting.model_menu import ModelMenu

        _orig_menu_init = ModelMenu.__init__
        _orig_menu_refresh = ModelMenu.refresh
        _watcher_started = {"flag": False}

        async def _watch_go_catalog():
            with _cache_lock:
                last_ver = _catalog_cache["version"]
            while True:
                try:
                    await asyncio.sleep(0.4)
                    st = await asyncio.to_thread(_go_get_json, "/v1/provider/status", 3)
                    ver = st.get("catalogVersion") if isinstance(st, dict) else None
                    if ver is None:
                        continue
                    with _cache_lock:
                        cached_ver = _catalog_cache["version"]
                    if last_ver is None:
                        last_ver = cached_ver if cached_ver is not None else ver
                    if ver != last_ver:
                        last_ver = ver
                        _invalidate_go_catalog()
                        data = await asyncio.to_thread(_fetch_go_local_catalog, True)
                        chatgpt_view = (data or {}).get("chatgpt") if isinstance(data, dict) else None
                        alive = []
                        for ref in list(_watched_menus):
                            m = ref()
                            if m is None:
                                continue
                            alive.append(ref)
                            if isinstance(chatgpt_view, dict) and "enabled" in chatgpt_view:
                                m.settings.chatgpt_enabled = bool(chatgpt_view["enabled"])
                            plan_src = getattr(getattr(m, "sources", None), "plan", None)
                            if plan_src is not None and hasattr(plan_src, "invalidate_models"):
                                plan_src.invalidate_models()
                            factory_src = getattr(getattr(m, "sources", None), "factory", None)
                            factory_dir = getattr(factory_src, "directory", None)
                            if factory_dir is not None and getattr(factory_dir, "_models", None):
                                await asyncio.to_thread(_enrich_factory_rows, factory_dir._models)
                            m.schedule()
                        _watched_menus[:] = alive
                except asyncio.CancelledError:
                    return
                except Exception:
                    continue

        def _patched_menu_init(self, *args, **kwargs):
            _orig_menu_init(self, *args, **kwargs)
            _watched_menus.append(weakref.ref(self))

        def _patched_menu_refresh(self, *, startup=False, refresh_profiles=False):
            if not _watcher_started["flag"]:
                try:
                    _watcher_started["flag"] = True
                    self._spawn(_watch_go_catalog())
                except Exception:
                    _watcher_started["flag"] = False
            try:
                snap = self._plan_snapshot()
                if isinstance(snap, dict) and "enabled" in snap:
                    self.settings.chatgpt_enabled = bool(snap["enabled"])
            except Exception:
                pass
            return _orig_menu_refresh(self, startup=startup, refresh_profiles=refresh_profiles)

        ModelMenu.__init__ = _patched_menu_init
        ModelMenu.refresh = _patched_menu_refresh
    except ImportError:
        pass

    try:
        from core.provider.api.backend import ApiBackend
        from core.provider.inference import (
            CallBegun,
            CallDone,
            Finished,
            ReasoningDelta,
            ReasoningDone,
            Started,
            TextDelta,
            TextDone,
            Usage,
        )
        from core.provider.openai.errors import ChatGPTError
    except ImportError:
        return

    _orig_specs = ApiBackend.specs
    _orig_stream = ApiBackend.stream

    def _go_backend_specs(self):
        try:
            data = _fetch_go_local_catalog(False)
            if isinstance(data, dict):
                return _go_api_specs_from(data) + _go_grok_specs_from(data) + _go_acp_specs_from(data)
        except Exception:
            pass
        return _orig_specs(self)

    ApiBackend.specs = _go_backend_specs

    async def _go_proxied_stream(self, request):
        url = bridge_url + "/v1/provider/stream"
        body = json.dumps(request, ensure_ascii=False).encode("utf-8")
        headers = {
            "Authorization": "Bearer " + bridge_token,
            "Content-Type": "application/json",
            "Accept": "application/x-ndjson",
        }
        loop = asyncio.get_running_loop()
        queue = asyncio.Queue()
        stop_flag = threading.Event()
        fallback = {"use_legacy": False}

        def _worker():
            req = urllib.request.Request(url, data=body, headers=headers, method="POST")
            try:
                with urllib.request.urlopen(req, timeout=180) as resp:
                    for raw_line in resp:
                        if stop_flag.is_set():
                            break
                        text = raw_line.decode("utf-8", errors="replace").strip()
                        if text:
                            loop.call_soon_threadsafe(queue.put_nowait, ("line", text))
            except urllib.error.HTTPError as exc:
                err_raw = exc.read().decode("utf-8", errors="replace")
                if exc.code == 404 and os.environ.get("WITTYCODE_GO_PROVIDER_FALLBACK", "1") == "1":
                    fallback["use_legacy"] = True
                else:
                    loop.call_soon_threadsafe(queue.put_nowait, ("http_err", (exc.code, err_raw)))
            except Exception as exc:
                loop.call_soon_threadsafe(queue.put_nowait, ("exc", str(exc)))
            finally:
                loop.call_soon_threadsafe(queue.put_nowait, ("eof", None))

        thread = threading.Thread(target=_worker, daemon=True)
        thread.start()

        last_usage = None
        try:
            while True:
                tag, payload = await queue.get()
                if tag == "eof":
                    break
                if tag == "http_err":
                    code, err_raw = payload
                    msg = err_raw
                    try:
                        parsed = json.loads(err_raw)
                        msg = parsed.get("message") or msg
                    except Exception:
                        pass
                    raise ChatGPTError(msg, status=code, code="api", transient=code in (429, 500, 502, 503, 504))
                if tag == "exc":
                    raise ChatGPTError(payload, code="network", transient=True)

                frame = json.loads(payload)
                kind = frame.get("kind", "")
                if kind == "started":
                    yield Started()
                elif kind == "text_delta":
                    yield TextDelta(frame.get("itemId", ""), frame.get("text", ""))
                elif kind == "text_done":
                    yield TextDone(frame.get("itemId", ""), frame.get("text", ""))
                elif kind == "reason_delta":
                    yield ReasoningDelta(frame.get("itemId", ""), frame.get("text", ""))
                elif kind == "reason_done":
                    yield ReasoningDone(frame.get("itemId", ""), frame.get("text", ""))
                elif kind == "tool_begun":
                    tc = frame.get("toolCall") or {}
                    yield CallBegun(frame.get("itemId", ""), tc.get("ID", ""), tc.get("Name", ""))
                elif kind == "tool_done":
                    tc = frame.get("toolCall") or {}
                    yield CallDone(frame.get("itemId", ""), tc.get("ID", ""), tc.get("Name", ""), tc.get("Arguments", "{}"))
                elif kind == "usage":
                    u = frame.get("usage") or {}
                    last_usage = Usage(
                        input_tokens=int(u.get("InputTokens") or 0),
                        cached_tokens=int(u.get("CachedTokens") or 0),
                        output_tokens=int(u.get("OutputTokens") or 0),
                        reasoning_tokens=int(u.get("ReasoningTokens") or 0),
                        cache_write_tokens=u.get("CacheWriteTokens"),
                    )
                elif kind == "finished":
                    fin = frame.get("finish") or {}
                    yield Finished(
                        usage=last_usage,
                        response_id=fin.get("ResponseID", ""),
                        incomplete=fin.get("Incomplete", ""),
                    )
                elif kind == "error":
                    err_obj = frame.get("error") or {}
                    raise ChatGPTError(
                        err_obj.get("message") or "Go provider stream error",
                        status=err_obj.get("statusCode") or None,
                        code=err_obj.get("kind") or "api",
                        transient=bool(err_obj.get("retryable")),
                    )
        finally:
            stop_flag.set()

        if fallback["use_legacy"]:
            async for ev in _orig_stream(self, request):
                yield ev

    ApiBackend.stream = _go_proxied_stream

    try:
        from core.provider.openai.plan_transport import PlanTransport

        async def _go_plan_stream(self, request, *, speed=None, model_info=None):
            req = dict(request)
            model = str(req.get("model") or "")
            if model and not model.startswith(("gpt:", "chatgpt:", "api:", "grok:", "acp:")):
                req["model"] = "gpt:" + model
            if speed is not None and getattr(speed, "tier", ""):
                req["service_tier"] = speed.tier
            async for ev in _go_proxied_stream(self, req):
                yield ev

        PlanTransport.stream = _go_plan_stream
    except ImportError:
        pass


_install_go_provider_hook()

from desktop.ui import service_entry

raise SystemExit(service_entry.main())
`

// antigravityCardScript is injected into a temporary copy of desktop/ui_dist/index.html at Electron launch
// to render the Antigravity CLI (ACP) detection card alongside Devin and Factory without editing the legacy repo.
// antigravityCardScript 在启动 Electron 时注入临时副本 HTML，在「账号与模型」页渲染与 Devin/Factory 风格一致的 Antigravity ACP 检测卡片（零改动旧仓库）。
const antigravityCardScript = `<script id="wittycode-go-antigravity-card">
(function () {
  if (window.__wittyAntigravityCardInstalled) return;
  window.__wittyAntigravityCardInstalled = true;

  var state = { cli: "missing", cliPath: "", path: "", enabled: true, models: [] };
  var busy = false;
  var loadedOnce = false;
  var notice = "";
  var cardEl = null;

  function envCmd() {
    return window.wittycode && window.wittycode.commands && window.wittycode.commands["providers.envStatus"];
  }

  function callAntigravity(action, arg) {
    var fn = envCmd();
    if (!fn) return Promise.resolve(state);
    var names = [action];
    if (arg !== undefined && arg !== null) names.push(String(arg));
    return fn({ names: names });
  }

  function clearChildren(el) {
    while (el.firstChild) el.removeChild(el.firstChild);
  }

  function renderCard() {
    if (!cardEl) return;
    var activeInput = cardEl.querySelector("input.antigravity-path-input");
    var draftPath = activeInput && document.activeElement === activeInput ? activeInput.value : null;

    clearChildren(cardEl);

    var found = state.cli === "found";
    var tone = busy ? "busy" : found ? "ok" : (state.path ? "warn" : "off");
    var statusText = busy
      ? "正在检测…"
      : found
        ? "已检测到 agy · 通过标准 ACP（agy acp）连接"
        : state.path
          ? "已保存的路径不可用 · 请清空恢复自动检测或修正路径"
          : "没有找到 agy 命令行 · 不影响其他模型使用";

    var head = document.createElement("header");
    head.className = "pcard-head";

    var left = document.createElement("div");
    var title = document.createElement("h4");
    title.textContent = "Antigravity CLI（ACP）";
    left.appendChild(title);

    var pstate = document.createElement("div");
    pstate.className = "pstate " + tone;
    var pdot = document.createElement("span");
    pdot.className = "pdot";
    pstate.appendChild(pdot);
    pstate.appendChild(document.createTextNode(statusText));
    left.appendChild(pstate);
    head.appendChild(left);

    var actions = document.createElement("div");
    actions.className = "pcard-actions";
    var recheckBtn = document.createElement("button");
    recheckBtn.type = "button";
    recheckBtn.className = "btn small";
    recheckBtn.textContent = "重新检测";
    recheckBtn.disabled = busy;
    recheckBtn.addEventListener("click", function () {
      refresh(true);
    });
    actions.appendChild(recheckBtn);
    head.appendChild(actions);
    cardEl.appendChild(head);

    var note1 = document.createElement("p");
    note1.className = "pcard-note";
    note1.appendChild(document.createTextNode("使用本机 Antigravity CLI，通过标准 ACP（"));
    var c1 = document.createElement("code");
    c1.textContent = "agy acp";
    note1.appendChild(c1);
    note1.appendChild(document.createTextNode("）连接，由 Go "));
    var c2 = document.createElement("code");
    c2.textContent = "core/provider/acp";
    note1.appendChild(c2);
    note1.appendChild(document.createTextNode(" 无状态翻译流式事件。未登录时可先在终端运行 "));
    var c3 = document.createElement("code");
    c3.textContent = "agy acp --login";
    note1.appendChild(c3);
    note1.appendChild(document.createTextNode(" 完成登录；WittyCode 不读取或复制其令牌。"));
    cardEl.appendChild(note1);

    var toggleRow = document.createElement("div");
    toggleRow.className = "pcard-row";
    var toggleText = document.createElement("div");
    var toggleLabel = document.createElement("div");
    toggleLabel.className = "field-label";
    toggleLabel.textContent = "在模型菜单中启用 Antigravity";
    var toggleHint = document.createElement("div");
    toggleHint.className = "field-hint";
    toggleHint.textContent = "关掉后只是隐藏，不会影响已打开的会话。";
    toggleText.appendChild(toggleLabel);
    toggleText.appendChild(toggleHint);
    toggleRow.appendChild(toggleText);

    var sw = document.createElement("button");
    sw.type = "button";
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-checked", state.enabled ? "true" : "false");
    sw.setAttribute("aria-label", "启用 Antigravity CLI");
    sw.className = "switch" + (state.enabled ? " on" : "");
    sw.disabled = busy;
    sw.appendChild(document.createElement("span"));
    sw.addEventListener("click", function () {
      configure({ enabled: !state.enabled });
    });
    toggleRow.appendChild(sw);
    cardEl.appendChild(toggleRow);

    var pathRow = document.createElement("div");
    pathRow.className = "pcard-row";
    pathRow.style.gap = "8px";
    var input = document.createElement("input");
    input.type = "text";
    input.className = "textin selectable mono antigravity-path-input";
    input.style.flex = "1";
    input.placeholder = "自动检测 agy（留空自动查找，或粘贴 agy 可执行文件完整路径）";
    input.value = draftPath !== null ? draftPath : (state.path || "");
    input.disabled = busy;
    var saveBtn = document.createElement("button");
    saveBtn.type = "button";
    saveBtn.className = "btn small";
    saveBtn.textContent = "保存路径";
    saveBtn.disabled = busy;
    saveBtn.addEventListener("click", function () {
      configure({ path: input.value.trim() });
    });
    input.addEventListener("keydown", function (ev) {
      if (ev.key === "Enter" && !ev.isComposing) {
        configure({ path: input.value.trim() });
      }
    });
    pathRow.appendChild(input);
    pathRow.appendChild(saveBtn);
    cardEl.appendChild(pathRow);

    if (notice) {
      var nEl = document.createElement("p");
      nEl.className = "pcard-note";
      nEl.textContent = notice;
      cardEl.appendChild(nEl);
    }

    if (found && state.cliPath) {
      var meta = document.createElement("div");
      meta.className = "pcard-meta";
      var pathSpan = document.createElement("span");
      pathSpan.className = "selectable";
      pathSpan.textContent = state.cliPath;
      meta.appendChild(pathSpan);
      if (Array.isArray(state.models) && state.models.length > 0) {
        var names = state.models.map(function (m) { return m.displayName || m.id; }).join("、");
        meta.appendChild(document.createTextNode(" · " + state.models.length + " 个模型：" + names));
      }
      cardEl.appendChild(meta);
    }

    var note2 = document.createElement("p");
    note2.className = "pcard-note faint";
    note2.textContent = "Antigravity 会话由外部 ACP CLI 执行。如尚未安装独立 CLI，安装后点击右上角「重新检测」或填写路径即可。";
    cardEl.appendChild(note2);
  }

  function refresh(isExplicit) {
    if (busy) return;
    busy = true;
    if (isExplicit) notice = "";
    renderCard();
    callAntigravity("__acp__:antigravity:account", isExplicit ? "refresh" : undefined)
      .then(function (val) {
        if (val && typeof val === "object" && "cli" in val) {
          state = val;
          loadedOnce = true;
          if (isExplicit) {
            notice = val.cli === "found"
              ? "已检测到 Antigravity CLI，模型列表已刷新。"
              : "未检测到 agy 命令行，请确认已安装或手动指定路径。";
          }
        }
      })
      .catch(function (err) {
        notice = "检测失败：" + (err && err.message ? err.message : String(err));
      })
      .finally(function () {
        busy = false;
        renderCard();
      });
  }

  function configure(patch) {
    if (busy) return;
    busy = true;
    notice = "";
    renderCard();
    callAntigravity("__acp__:antigravity:configure", JSON.stringify(patch))
      .then(function (val) {
        if (val && typeof val === "object" && "cli" in val) {
          state = val;
          loadedOnce = true;
          if ("enabled" in patch) {
            notice = !val.enabled
              ? "已停用 Antigravity 模型；已打开的会话不被中断。"
              : val.cli === "found"
                ? "已启用 Antigravity CLI，正在刷新模型菜单。"
                : "已开启开关，但尚未检测到 agy 命令行。";
          } else if ("path" in patch) {
            notice = val.cli === "found"
              ? "路径已保存，已检测到 Antigravity CLI。"
              : val.path
                ? "路径已保存，但该位置找不到可执行文件。"
                : "已恢复自动检测。";
          }
        }
      })
      .catch(function (err) {
        notice = "保存失败：" + (err && err.message ? err.message : String(err));
      })
      .finally(function () {
        busy = false;
        renderCard();
      });
  }

  function ensureCard() {
    var container = document.querySelector(".providers");
    if (!container) {
      cardEl = null;
      return;
    }
    var existing = container.querySelector(".antigravity-card");
    if (existing) {
      cardEl = existing;
      return;
    }
    cardEl = document.createElement("section");
    cardEl.className = "pcard antigravity-card";
    var factoryCard = container.querySelector(".factory-card");
    if (factoryCard && factoryCard.parentNode === container) {
      factoryCard.insertAdjacentElement("afterend", cardEl);
    } else {
      container.appendChild(cardEl);
    }
    renderCard();
    if (!loadedOnce) {
      refresh(false);
    }
  }

  if (window.wittycode && typeof window.wittycode.onEvent === "function") {
    window.wittycode.onEvent(function (name, payload) {
      if (name === "accounts" && payload && payload.antigravity) {
        state = payload.antigravity;
        loadedOnce = true;
        renderCard();
      }
    });
  }

  function startObserver() {
    ensureCard();
    var observer = new MutationObserver(function () {
      ensureCard();
    });
    observer.observe(document.body || document.documentElement, { childList: true, subtree: true });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", startObserver);
  } else {
    startObserver();
  }
})();
</script>`

// editorEffortsScript is injected into the temporary Electron HTML copy so ProviderEditor's
// per-model reasoning dropdown dynamically hides effort levels unsupported by that model via Go's spec catalog.
// editorEffortsScript 在启动 Electron 时注入临时 HTML，向 Go 查询每个模型的真实思考档位，在 API 编辑页下拉菜单中自动屏蔽不支持的档位。
const editorEffortsScript = `<script id="wittycode-go-editor-efforts">
(function () {
  if (window.__wittyEditorEffortsInstalled) return;
  window.__wittyEditorEffortsInstalled = true;

  var cache = Object.create(null);
  var inflight = Object.create(null);
  var LABEL_TO_EFFORT = {
    "off": "off",
    "minimal": "minimal",
    "low": "low",
    "medium": "medium",
    "high": "high",
    "xhigh": "xhigh",
    "max": "max"
  };

  function envCmd() {
    return window.wittycode && window.wittycode.commands && window.wittycode.commands["providers.envStatus"];
  }

  function readEditorContext() {
    var pe = document.querySelector(".pe");
    if (!pe) return null;
    var baseInput = pe.querySelector('input[aria-label="Base URL"]');
    var baseUrl = baseInput ? String(baseInput.value || "").trim() : "";
    var kind = "generic-chat-completion-api";
    var stacks = pe.querySelectorAll(".stack");
    for (var i = 0; i < stacks.length; i++) {
      var lbl = stacks[i].querySelector(".stack-label");
      if (lbl && lbl.textContent && lbl.textContent.trim() === "接口类型") {
        var btn = stacks[i].querySelector("button.selectbox");
        var txt = btn ? String(btn.textContent || "") : "";
        if (txt.indexOf("Responses") >= 0) kind = "openai";
        else if (txt.indexOf("Anthropic") >= 0) kind = "anthropic";
        else if (txt.indexOf("Bedrock") >= 0) kind = "bedrock-converse";
        else kind = "generic-chat-completion-api";
        break;
      }
    }
    return { pe: pe, kind: kind, baseUrl: baseUrl };
  }

  function cacheKey(kind, baseUrl, modelId) {
    return kind + "|" + baseUrl.toLowerCase() + "|" + modelId.toLowerCase();
  }

  function requestEfforts(kind, baseUrl, modelIds) {
    var fn = envCmd();
    if (!fn || !modelIds.length) return Promise.resolve();
    var missing = [];
    for (var i = 0; i < modelIds.length; i++) {
      var id = modelIds[i];
      var k = cacheKey(kind, baseUrl, id);
      if (!cache[k] && !inflight[k]) {
        inflight[k] = true;
        missing.push(id);
      }
    }
    if (!missing.length) return Promise.resolve();

    var payload = JSON.stringify({ kind: kind, baseUrl: baseUrl, models: missing });
    return fn({ names: ["__meta__:model:efforts", payload] })
      .then(function (res) {
        var map = res && res.models ? res.models : {};
        for (var i = 0; i < missing.length; i++) {
          var id = missing[i];
          var k = cacheKey(kind, baseUrl, id);
          delete inflight[k];
          if (map[id]) {
            cache[k] = map[id];
          }
        }
        filterAllOpenMenus();
      })
      .catch(function () {
        for (var i = 0; i < missing.length; i++) {
          delete inflight[cacheKey(kind, baseUrl, missing[i])];
        }
      });
  }

  function isReasoningMenu(menu) {
    var items = menu.querySelectorAll("button.menu-item");
    for (var i = 0; i < items.length; i++) {
      var lbl = items[i].querySelector(".menu-label");
      var desc = items[i].querySelector(".menu-desc");
      if (lbl && lbl.textContent && lbl.textContent.trim() === "无" &&
          desc && desc.textContent && desc.textContent.indexOf("不提供推理档位") >= 0) {
        return true;
      }
    }
    return false;
  }

  function applyFilterToMenu(row, menu, kind, baseUrl) {
    if (!isReasoningMenu(menu)) return;
    var idInput = row.querySelector('input[aria-label="模型 ID"]');
    var modelId = idInput ? String(idInput.value || "").trim() : "";
    if (!modelId) return;

    var key = cacheKey(kind, baseUrl, modelId);
    var spec = cache[key];
    if (!spec) {
      requestEfforts(kind, baseUrl, [modelId]);
      return;
    }

    var allowed = null;
    if (spec.known) {
      allowed = Object.create(null);
      var list = Array.isArray(spec.efforts) ? spec.efforts : [];
      for (var i = 0; i < list.length; i++) {
        allowed[String(list[i]).toLowerCase()] = true;
      }
    }

    var items = menu.querySelectorAll("button.menu-item");
    var changed = false;
    for (var j = 0; j < items.length; j++) {
      var item = items[j];
      var lbl = item.querySelector(".menu-label");
      var raw = lbl ? String(lbl.textContent || "").trim() : "";
      if (raw === "无") {
        if (item.style.display === "none") {
          item.style.display = "";
          changed = true;
        }
        continue;
      }
      var eff = LABEL_TO_EFFORT[raw.toLowerCase()];
      if (!eff) continue;
      var hide = allowed !== null && !allowed[eff];
      var want = hide ? "none" : "";
      if (item.style.display !== want) {
        item.style.display = want;
        changed = true;
      }
    }

    if (changed) {
      var trigger = menu.previousElementSibling;
      if (trigger && trigger.tagName === "BUTTON") {
        var tr = trigger.getBoundingClientRect();
        var mr = menu.getBoundingClientRect();
        if (mr.height > 0 && mr.top < tr.top && (tr.top - mr.bottom) > 12) {
          var nextTop = Math.max(8, tr.top - mr.height - 6);
          menu.style.top = nextTop + "px";
        }
      }
    }
  }

  function filterAllOpenMenus() {
    var ctx = readEditorContext();
    if (!ctx) return;
    var rows = ctx.pe.querySelectorAll(".mtable .mrow:not(.mhead)");
    var toPrefetch = [];
    for (var i = 0; i < rows.length; i++) {
      var row = rows[i];
      var idInput = row.querySelector('input[aria-label="模型 ID"]');
      var modelId = idInput ? String(idInput.value || "").trim() : "";
      if (modelId && !cache[cacheKey(ctx.kind, ctx.baseUrl, modelId)]) {
        toPrefetch.push(modelId);
      }
      var menu = row.querySelector('.menu[role="menu"]');
      if (menu) {
        applyFilterToMenu(row, menu, ctx.kind, ctx.baseUrl);
      }
    }
    if (toPrefetch.length) {
      requestEfforts(ctx.kind, ctx.baseUrl, toPrefetch);
    }
  }

  function startObserver() {
    filterAllOpenMenus();
    var observer = new MutationObserver(function () {
      filterAllOpenMenus();
    });
    observer.observe(document.body || document.documentElement, { childList: true, subtree: true });
    document.addEventListener("change", function (ev) {
      if (ev.target && ev.target.closest && ev.target.closest(".pe")) {
        filterAllOpenMenus();
      }
    }, true);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", startObserver);
  } else {
    startObserver();
  }
})();
</script>`

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// Config controls how the temporary Python sidecar and legacy Electron host are
// discovered, configured, and started.
type Config struct {
	// LegacyRoot overrides the legacy Python WittyCode repository path.
	LegacyRoot string
	// PythonExe overrides the Python interpreter path used for the sidecar.
	PythonExe string
	// SettingsPath overrides settings.json forwarded to Electron and Python.
	SettingsPath string
	// Projects lists startup project directories forwarded via repeatable --project flags.
	Projects []string
	// PageFile overrides the built desktop/ui_dist/index.html passed to Electron.
	PageFile string
	// Preview starts Electron in isolated design-preview mode without a backend service.
	Preview bool
	// Debug forwards --service-debug to Electron and --debug to the Python sidecar.
	Debug bool

	// CustomPythonScript replaces the default WittyCode service_entry bootstrap when non-empty.
	// Primarily used by tests to exercise real Python subprocess framing without requiring the legacy venv.
	CustomPythonScript string
	// Stderr receives diagnostic logs emitted by the Python sidecar (defaults to os.Stderr).
	Stderr io.Writer
}

// PythonProcess owns one running Python sidecar child process, its binary stdio pipes,
// and its OS-level process-tree guard.
type PythonProcess struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	guard      *processGuard
	scriptFile string

	done    chan struct{}
	waitErr error

	closeOnce sync.Once
	closeErr  error
}

//endregion -----------------------------------------------------------------
// region Constructors ------------------------------------------------------

// StartPythonProcess spawns the temporary Python sidecar under an OS process-tree guard.
// Shutdown is managed via Close so Python receives stdin EOF and can run graceful cleanup.
func StartPythonProcess(ctx context.Context, cfg Config, bridgeURL, bridgeToken string) (*PythonProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	legacyRoot, err := resolveSidecarRoot(cfg)
	if err != nil {
		return nil, err
	}

	pythonExe, err := ResolvePythonExe(cfg.PythonExe, legacyRoot)
	if err != nil {
		return nil, err
	}

	cmd, scriptFile, err := buildSidecarCmd(pythonExe, legacyRoot, cfg, bridgeURL, bridgeToken)
	if err != nil {
		return nil, err
	}
	cleanupScript := func() {
		if scriptFile != "" {
			_ = os.Remove(scriptFile)
		}
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanupScript()
		return nil, fmt.Errorf("create python stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		cleanupScript()
		return nil, fmt.Errorf("create python stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		cleanupScript()
		return nil, fmt.Errorf("start python sidecar: %w", err)
	}

	guard, err := attachProcessGuard(cmd.Process.Pid)
	if err != nil {
		// Fail closed if OS process-tree teardown cannot be guaranteed.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		cleanupScript()
		return nil, fmt.Errorf("attach process guard: %w", err)
	}

	proc := &PythonProcess{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     stdout,
		guard:      guard,
		scriptFile: scriptFile,
		done:       make(chan struct{}),
	}

	// Single waiter goroutine: exits as soon as cmd.Wait returns (guaranteed by Close).
	go func() {
		proc.waitErr = cmd.Wait()
		close(proc.done)
	}()

	return proc, nil
}

//endregion -----------------------------------------------------------------
// region Methods -----------------------------------------------------------

// Stdin returns the binary stdin pipe of the Python sidecar.
func (p *PythonProcess) Stdin() io.WriteCloser {
	return p.stdin
}

// Stdout returns the binary stdout pipe emitting 4-byte length-prefixed frames from Python.
func (p *PythonProcess) Stdout() io.ReadCloser {
	return p.stdout
}

// Done is closed once the Python sidecar process has exited.
func (p *PythonProcess) Done() <-chan struct{} {
	return p.done
}

// WaitErr returns the exit error of the Python process after Done is closed.
func (p *PythonProcess) WaitErr() error {
	return p.waitErr
}

// Close initiates graceful shutdown by closing stdin (EOF), waits up to timeout,
// and terminates any remaining descendant processes through the OS process guard.
func (p *PythonProcess) Close(timeout time.Duration) error {
	p.closeOnce.Do(func() {
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		if timeout <= 0 {
			timeout = DefaultShutdownTimeout
		}

		select {
		case <-p.done:
		case <-time.After(timeout):
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			_ = p.guard.Close()
			<-p.done
		}

		_ = p.guard.Close()
		if p.scriptFile != "" {
			_ = os.Remove(p.scriptFile)
		}
		p.closeErr = p.waitErr
	})
	return p.closeErr
}

//endregion -----------------------------------------------------------------
// region Functions ---------------------------------------------------------

// ResolveLegacyRoot locates the legacy WittyCode repository root containing desktop/ui/service_entry.py.
// Precedence: explicit override -> WITTYCODE_LEGACY_ROOT -> sibling ../WittyCode.
func ResolveLegacyRoot(override string) (string, error) {
	candidates := legacyRootCandidates(override)
	tried := make([]string, 0, len(candidates))

	for _, raw := range candidates {
		abs, err := filepath.Abs(raw)
		if err != nil {
			continue
		}
		tried = append(tried, abs)

		marker := filepath.Join(abs, "desktop", "ui", "service_entry.py")
		if isFile(marker) {
			return abs, nil
		}
	}

	if len(tried) == 0 {
		return "", fmt.Errorf("locate legacy root: set --legacy-root or %s", EnvLegacyRoot)
	}
	return "", fmt.Errorf("locate legacy root: missing desktop/ui/service_entry.py in [%s]", strings.Join(tried, ", "))
}

// ResolvePythonExe locates the Python interpreter used to run the temporary sidecar.
// Precedence: explicit override -> WITTYCODE_LEGACY_PYTHON -> <legacyRoot>/.venv -> PATH.
func ResolvePythonExe(override, legacyRoot string) (string, error) {
	if v := strings.TrimSpace(override); v != "" {
		if exe, ok := probePython(v); ok {
			return exe, nil
		}
		return "", fmt.Errorf("resolve python override %q: executable not found", v)
	}

	if v := strings.TrimSpace(os.Getenv(EnvLegacyPython)); v != "" {
		if exe, ok := probePython(v); ok {
			return exe, nil
		}
		return "", fmt.Errorf("resolve %s %q: executable not found", EnvLegacyPython, v)
	}

	if legacyRoot != "" {
		if exe, ok := probePython(venvPythonPath(legacyRoot)); ok {
			return exe, nil
		}
	}

	for _, name := range []string{"python", "python3"} {
		if exe, ok := probePython(name); ok {
			return exe, nil
		}
	}

	return "", fmt.Errorf("resolve python: interpreter not found, set --python or %s", EnvLegacyPython)
}

// LaunchElectron starts the legacy Electron desktop window and passes the current Go
// executable as --python so Electron spawns Go as the primary stdio backend host.
func LaunchElectron(ctx context.Context, cfg Config) (int, error) {
	legacyRoot, err := ResolveLegacyRoot(cfg.LegacyRoot)
	if err != nil {
		return 1, err
	}

	hostDir := filepath.Join(legacyRoot, "desktop", "ui")
	electronExe := filepath.Join(hostDir, "node_modules", "electron", "dist", electronBinaryName())
	entryJS := filepath.Join(hostDir, "build", "entry.js")
	if !isFile(electronExe) || !isFile(entryJS) {
		return 1, fmt.Errorf("launch electron: missing built host (%s or %s)", electronExe, entryJS)
	}

	pageFile, err := resolvePageFile(cfg.PageFile, legacyRoot)
	if err != nil {
		return 1, err
	}
	patchedPage, cleanupPage, err := preparePatchedPageFile(pageFile)
	if err == nil {
		defer cleanupPage()
		pageFile = patchedPage
	}

	selfExe, err := os.Executable()
	if err != nil {
		return 1, fmt.Errorf("resolve current executable: %w", err)
	}

	pythonExe := ""
	if !cfg.Preview {
		pythonExe, err = ResolvePythonExe(cfg.PythonExe, legacyRoot)
		if err != nil {
			return 1, err
		}
	}

	args, err := buildElectronArgs(entryJS, pageFile, selfExe, cfg)
	if err != nil {
		return 1, err
	}

	cmd := exec.Command(electronExe, args...)
	cmd.Dir = legacyRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = mergeEnv(os.Environ(), map[string]string{
		EnvLegacyRoot:   legacyRoot,
		EnvLegacyPython: pythonExe,
	})

	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("start electron host: %w", err)
	}

	guard, err := attachProcessGuard(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return 1, fmt.Errorf("attach electron process guard: %w", err)
	}
	defer func() { _ = guard.Close() }()

	done := make(chan error, 1)
	// Single waiter goroutine: exits as soon as Electron terminates (or guard closes on ctx cancel).
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if err == nil {
			return 0, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 1, fmt.Errorf("run electron host: %w", err)

	case <-ctx.Done():
		_ = guard.Close()
		<-done
		return 130, nil
	}
}

func resolveSidecarRoot(cfg Config) (string, error) {
	if cfg.CustomPythonScript == "" {
		return ResolveLegacyRoot(cfg.LegacyRoot)
	}
	if strings.TrimSpace(cfg.LegacyRoot) == "" {
		return "", nil
	}
	abs, err := filepath.Abs(cfg.LegacyRoot)
	if err != nil {
		return "", fmt.Errorf("resolve legacy root: %w", err)
	}
	return abs, nil
}

// buildSidecarCmd writes the sidecar bootstrap script to a temporary .py file (avoiding Windows' 32KB CreateProcess
// command-line limit) and builds the hidden Python exec.Cmd.
// buildSidecarCmd 将侧车引导脚本写入临时 .py 文件（彻底规避 Windows 32KB 命令行长度限制），并构造隐藏窗口的 Python 启动命令。
func buildSidecarCmd(pythonExe, legacyRoot string, cfg Config, bridgeURL, bridgeToken string) (*exec.Cmd, string, error) {
	script := cfg.CustomPythonScript
	if script == "" {
		script = bootstrapScript
	}

	tmp, err := os.CreateTemp("", "wittycode-sidecar-*.py")
	if err != nil {
		return nil, "", fmt.Errorf("create sidecar bootstrap script: %w", err)
	}
	scriptPath := tmp.Name()
	if _, err := tmp.WriteString(script); err != nil {
		_ = tmp.Close()
		_ = os.Remove(scriptPath)
		return nil, "", fmt.Errorf("write sidecar bootstrap script: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(scriptPath)
		return nil, "", fmt.Errorf("close sidecar bootstrap script: %w", err)
	}

	args := []string{"-B", scriptPath}
	if v := strings.TrimSpace(cfg.SettingsPath); v != "" {
		args = append(args, "--settings", v)
	}
	for _, project := range cfg.Projects {
		if strings.TrimSpace(project) != "" {
			args = append(args, "--project", project)
		}
	}
	if cfg.Debug {
		args = append(args, "--debug")
	}

	cmd := exec.Command(pythonExe, args...)
	if legacyRoot != "" {
		cmd.Dir = legacyRoot
	}
	configureHiddenProcess(cmd)

	overrides := map[string]string{
		"PYTHONDONTWRITEBYTECODE": "1",
		"PYTHONUTF8":              "1",
		EnvBridgeURL:              bridgeURL,
		EnvBridgeToken:            bridgeToken,
	}
	if legacyRoot != "" {
		overrides[EnvLegacyRoot] = legacyRoot
		overrides["PYTHONPATH"] = prependPathList(legacyRoot, os.Getenv("PYTHONPATH"))
	}
	cmd.Env = mergeEnv(os.Environ(), overrides)

	if cfg.Stderr != nil {
		cmd.Stderr = cfg.Stderr
	} else {
		cmd.Stderr = os.Stderr
	}
	return cmd, scriptPath, nil
}

func legacyRootCandidates(override string) []string {
	if v := strings.TrimSpace(override); v != "" {
		return []string{v}
	}
	if v := strings.TrimSpace(os.Getenv(EnvLegacyRoot)); v != "" {
		return []string{v}
	}

	var candidates []string
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(cwd), "WittyCode"))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(filepath.Dir(exeDir), "WittyCode"))
	}
	return candidates
}

func probePython(raw string) (string, bool) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", false
	}
	cleaned = normalizePythonPath(cleaned)

	if abs, err := filepath.Abs(cleaned); err == nil && isFile(abs) {
		return abs, true
	}
	if found, err := exec.LookPath(cleaned); err == nil {
		return found, true
	}
	return "", false
}

// preparePatchedPageFile injects the runtime Antigravity ACP card and ProviderEditor effort-filter scripts
// into a temporary copy of index.html so the legacy desktop/ui_dist/index.html stays completely unmodified on disk.
// preparePatchedPageFile 将 Antigravity ACP 卡片与 API 编辑页思考档位过滤脚本注入 index.html 临时副本，零改动旧仓库。
func preparePatchedPageFile(origPageFile string) (string, func(), error) {
	raw, err := os.ReadFile(origPageFile)
	if err != nil {
		return "", func() {}, err
	}
	html := string(raw)
	var scripts []string
	if !strings.Contains(html, `id="wittycode-go-antigravity-card"`) {
		scripts = append(scripts, antigravityCardScript)
	}
	if !strings.Contains(html, `id="wittycode-go-editor-efforts"`) {
		scripts = append(scripts, editorEffortsScript)
	}
	if len(scripts) == 0 {
		return origPageFile, func() {}, nil
	}
	injected := strings.Join(scripts, "\n")
	lower := strings.ToLower(html)
	idx := strings.LastIndex(lower, "</body>")
	var patched string
	if idx >= 0 {
		patched = html[:idx] + "\n" + injected + "\n" + html[idx:]
	} else {
		patched = html + "\n" + injected + "\n"
	}

	tmpFile, err := os.CreateTemp("", "wittycode-ui-*.html")
	if err != nil {
		return "", func() {}, err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.WriteString(patched); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", func() {}, err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", func() {}, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func resolvePageFile(override, legacyRoot string) (string, error) {
	pageFile := strings.TrimSpace(override)
	if pageFile == "" {
		pageFile = filepath.Join(legacyRoot, "desktop", "ui_dist", "index.html")
	} else {
		abs, err := filepath.Abs(pageFile)
		if err != nil {
			return "", fmt.Errorf("resolve page file: %w", err)
		}
		pageFile = abs
	}

	if !isFile(pageFile) {
		return "", fmt.Errorf("launch electron: missing built page %s", pageFile)
	}
	return pageFile, nil
}

func buildElectronArgs(entryJS, pageFile, selfExe string, cfg Config) ([]string, error) {
	args := []string{
		entryJS,
		"--page", pageFile,
		"--python", selfExe,
	}

	settingsOverride := strings.TrimSpace(cfg.SettingsPath)
	if settingsOverride == "" {
		settingsOverride = strings.TrimSpace(os.Getenv(EnvSettings))
	}
	if settingsOverride != "" {
		absSettings, err := filepath.Abs(settingsOverride)
		if err != nil {
			return nil, fmt.Errorf("resolve settings path: %w", err)
		}
		profileDir := filepath.Join(filepath.Dir(absSettings), "electron")
		args = append(args,
			fmt.Sprintf("--user-data-dir=%s", profileDir),
			"--settings", absSettings,
		)
	}

	for _, project := range cfg.Projects {
		absProj, err := filepath.Abs(project)
		if err != nil {
			return nil, fmt.Errorf("resolve project path: %w", err)
		}
		args = append(args, "--project", absProj)
	}

	if cfg.Preview {
		args = append(args, "--preview")
	}
	if cfg.Debug {
		// Mirror desktop/__main__.py: --debug is a retired Node switch; Electron expects --service-debug.
		args = append(args, "--service-debug")
	}
	return args, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func prependPathList(dir, existing string) string {
	if existing == "" {
		return dir
	}
	return dir + string(os.PathListSeparator) + existing
}

func mergeEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	seen := make(map[string]struct{}, len(overrides))

	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		if matchedKey, ok := findOverrideKey(k, overrides); ok {
			if _, exists := seen[matchedKey]; !exists {
				out = append(out, matchedKey+"="+overrides[matchedKey])
				seen[matchedKey] = struct{}{}
			}
			continue
		}
		out = append(out, entry)
	}

	for k, v := range overrides {
		if _, exists := seen[k]; !exists {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func findOverrideKey(key string, overrides map[string]string) (string, bool) {
	for ovKey := range overrides {
		if envKeyEqual(key, ovKey) {
			return ovKey, true
		}
	}
	return "", false
}

//endregion -----------------------------------------------------------------
