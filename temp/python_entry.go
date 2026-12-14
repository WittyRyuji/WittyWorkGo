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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wittycode/core/locale"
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

_GO_LOCALE = json.loads(__WITTY_LOCALE_JSON__)


def _loc(key, **kwargs):
    text = _GO_LOCALE.get(key, key)
    for name, val in kwargs.items():
        text = text.replace("{" + name + "}", str(val))
    return text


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
                    provider_name=_loc("provider.grok.subscription_name"),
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
                    raise GrokError(_loc("provider.grok.auth_denied"))
                raise GrokError(_loc("provider.grok.device_auth_failed", status=status))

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

  var LOCALE = window.__wittyDesktopLocale || __WITTY_DESKTOP_LOCALE__;
  window.__wittyDesktopLocale = LOCALE;
  function t(key, vars) {
    var dict = window.__wittyDesktopLocale || LOCALE;
    var text = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
    if (!vars) return text;
    return text.replace(/\{([a-z][a-z0-9_]*)\}/g, function (whole, name) {
      return Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : whole;
    });
  }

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
      ? t("antigravity.status.checking")
      : found
        ? t("antigravity.status.found")
        : state.path
          ? t("antigravity.status.invalid_path")
          : t("antigravity.status.missing");

    var head = document.createElement("header");
    head.className = "pcard-head";

    var left = document.createElement("div");
    var title = document.createElement("h4");
    title.textContent = t("antigravity.card.title");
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
    recheckBtn.textContent = t("antigravity.action.recheck");
    recheckBtn.disabled = busy;
    recheckBtn.addEventListener("click", function () {
      refresh(true);
    });
    actions.appendChild(recheckBtn);
    head.appendChild(actions);
    cardEl.appendChild(head);

    var note1 = document.createElement("p");
    note1.className = "pcard-note";
    note1.appendChild(document.createTextNode(t("antigravity.note.intro_before_cmd")));
    var c1 = document.createElement("code");
    c1.textContent = "agy acp";
    note1.appendChild(c1);
    note1.appendChild(document.createTextNode(t("antigravity.note.intro_after_cmd")));
    var c2 = document.createElement("code");
    c2.textContent = "core/provider/acp";
    note1.appendChild(c2);
    note1.appendChild(document.createTextNode(t("antigravity.note.intro_after_pkg")));
    var c3 = document.createElement("code");
    c3.textContent = "agy acp --login";
    note1.appendChild(c3);
    note1.appendChild(document.createTextNode(t("antigravity.note.intro_after_login")));
    cardEl.appendChild(note1);

    var toggleRow = document.createElement("div");
    toggleRow.className = "pcard-row";
    var toggleText = document.createElement("div");
    var toggleLabel = document.createElement("div");
    toggleLabel.className = "field-label";
    toggleLabel.textContent = t("antigravity.toggle.label");
    var toggleHint = document.createElement("div");
    toggleHint.className = "field-hint";
    toggleHint.textContent = t("antigravity.toggle.hint");
    toggleText.appendChild(toggleLabel);
    toggleText.appendChild(toggleHint);
    toggleRow.appendChild(toggleText);

    var sw = document.createElement("button");
    sw.type = "button";
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-checked", state.enabled ? "true" : "false");
    sw.setAttribute("aria-label", t("antigravity.toggle.aria_label"));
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
    input.placeholder = t("antigravity.path.placeholder");
    input.value = draftPath !== null ? draftPath : (state.path || "");
    input.disabled = busy;
    var saveBtn = document.createElement("button");
    saveBtn.type = "button";
    saveBtn.className = "btn small";
    saveBtn.textContent = t("antigravity.action.save_path");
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
        var names = state.models.map(function (m) { return m.displayName || m.id; }).join(t("antigravity.meta.list_separator"));
        meta.appendChild(document.createTextNode(t("antigravity.meta.models", { count: state.models.length, names: names })));
      }
      cardEl.appendChild(meta);
    }

    var note2 = document.createElement("p");
    note2.className = "pcard-note faint";
    note2.textContent = t("antigravity.note.footer");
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
              ? t("antigravity.notice.found_refreshed")
              : t("antigravity.notice.not_found");
          }
        }
      })
      .catch(function (err) {
        notice = t("antigravity.notice.check_failed", { detail: err && err.message ? err.message : String(err) });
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
              ? t("antigravity.notice.disabled")
              : val.cli === "found"
                ? t("antigravity.notice.enabled_refreshing")
                : t("antigravity.notice.enabled_missing");
          } else if ("path" in patch) {
            notice = val.cli === "found"
              ? t("antigravity.notice.path_saved_found")
              : val.path
                ? t("antigravity.notice.path_saved_missing")
                : t("antigravity.notice.auto_detect_restored");
          }
        }
      })
      .catch(function (err) {
        notice = t("antigravity.notice.save_failed", { detail: err && err.message ? err.message : String(err) });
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

  window.addEventListener("wittycode:locale-changed", function (ev) {
    if (ev && ev.detail && ev.detail.catalog) {
      LOCALE = ev.detail.catalog;
      window.__wittyDesktopLocale = LOCALE;
      renderCard();
    }
  });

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

// interfaceSettingsScript injects a live Go-backed Interface Settings panel (language, color scheme,
// UI & code fonts, font size, zoom scale, and core/locale live preview) into the temporary Electron HTML copy.
// interfaceSettingsScript 在启动 Electron 时注入界面设置面板（语言、明暗配色、字体、字号、缩放与 core/locale 实时预览），零改动旧仓库。
const interfaceSettingsScript = `<script id="wittycode-go-interface-settings">
(function () {
  if (window.__wittyInterfaceSettingsInstalled) return;
  window.__wittyInterfaceSettingsInstalled = true;

  var LOCALE = __WITTY_DESKTOP_LOCALE__;
  window.__wittyDesktopLocale = LOCALE;

  var state = {
    settings: {
      language: __WITTY_INITIAL_LANG__,
      theme: "system",
      fontFamily: "",
      monoFontFamily: "",
      fontSize: 15,
      zoom: 1.0
    },
    languages: __WITTY_DESKTOP_LANGS__,
    languageNames: __WITTY_DESKTOP_LANG_NAMES__,
    catalog: LOCALE
  };
  var loadedOnce = false;
  var busy = false;
  var notice = "";
  var panelEl = null;

  var UI_FONT_OPTIONS = [
    { value: "", key: "settings.interface.font_default" },
    { value: "system-ui, -apple-system, 'Segoe UI', sans-serif", key: "settings.interface.font_system_ui" },
    { value: "'Microsoft YaHei UI', 'PingFang SC', 'Noto Sans CJK SC', sans-serif", key: "settings.interface.font_yahei" },
    { value: "Georgia, 'Noto Serif CJK SC', 'Songti SC', serif", key: "settings.interface.font_serif" }
  ];

  var MONO_FONT_OPTIONS = [
    { value: "", key: "settings.interface.mono_default" },
    { value: "'Cascadia Mono', Consolas, 'Microsoft YaHei UI', monospace", key: "settings.interface.mono_cascadia" },
    { value: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace", key: "settings.interface.mono_system" }
  ];

  function t(key, vars) {
    var dict = window.__wittyDesktopLocale || LOCALE;
    var text = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
    if (!vars) return text;
    return text.replace(/\{([a-z][a-z0-9_]*)\}/g, function (whole, name) {
      return Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : whole;
    });
  }

  function envCmd() {
    return window.wittycode && window.wittycode.commands && window.wittycode.commands["providers.envStatus"];
  }

  function callInterface(action, payload) {
    var fn = envCmd();
    if (!fn) return Promise.resolve(null);
    var names = [action];
    if (payload !== undefined) names.push(JSON.stringify(payload));
    return fn({ names: names });
  }

  function clearChildren(el) {
    while (el.firstChild) el.removeChild(el.firstChild);
  }

  function ensureBaseStyles() {
    if (document.getElementById("wittycode-go-interface-style")) return;
    var style = document.createElement("style");
    style.id = "wittycode-go-interface-style";
    style.textContent =
      ".settings-scroll:has(.witty-interface-panel) > .field { display: none !important; }\n" +
      ".witty-interface-panel { display: flex; flex-direction: column; gap: 16px; }\n" +
      ".witty-if-select { width: 100%; max-width: 320px; height: 32px; padding: 0 10px; background: var(--bg); color: var(--fg); border: 1px solid var(--line-s); border-radius: 0; font: var(--fs-ui)/1 var(--font-sans); }\n" +
      ".witty-if-range-row { display: flex; align-items: center; gap: 10px; max-width: 360px; }\n" +
      ".witty-if-range-row input[type=range] { flex: 1; accent-color: var(--fg); }\n" +
      ".witty-if-val { min-width: 48px; text-align: center; font: 700 12.5px var(--font-mono); font-variant-numeric: tabular-nums; }\n" +
      ".witty-if-preview { padding: 12px 14px; border: 1px solid var(--line-s); background: var(--code-bg); display: flex; flex-direction: column; gap: 6px; }\n" +
      ".witty-if-preview-title { font: 700 12.5px var(--font-sans); }\n" +
      ".witty-if-preview-meta { font: 12px/1.5 var(--font-mono); color: var(--muted); }\n" +
      ".witty-if-preview-sample { font: 13px/1.5 var(--font-sans); }\n" +
      ".witty-if-footer { display: flex; align-items: center; gap: 12px; padding-top: 8px; border-top: 1px solid var(--line); }\n" +
      ".witty-if-notice { font-size: 12px; color: var(--muted); }\n";
    (document.head || document.documentElement).appendChild(style);
  }

  function resolveThemeMode(choice) {
    if (choice === "light" || choice === "dark") return choice;
    if (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches) {
      return "dark";
    }
    return "light";
  }

  function applyVisuals() {
    ensureBaseStyles();
    var cfg = state.settings;
    var root = document.documentElement;
    var effectiveTheme = resolveThemeMode(cfg.theme);
    if (root.getAttribute("data-theme") !== effectiveTheme) {
      root.setAttribute("data-theme", effectiveTheme);
    }

    var fs = Number(cfg.fontSize) || 15;
    if (fs < 12) fs = 12;
    if (fs > 22) fs = 22;
    var uiFS = Math.max(11, Math.round((fs - 1.5) * 2) / 2);
    var codeFS = Math.max(11, fs - 2);

    var varLines = [
      "--fs-body: " + fs + "px !important;",
      "--fs-ui: " + uiFS + "px !important;",
      "--fs-code: " + codeFS + "px !important;"
    ];
    if (cfg.fontFamily) {
      varLines.push("--font-sans: " + cfg.fontFamily + " !important;");
    }
    if (cfg.monoFontFamily) {
      varLines.push("--font-mono: " + cfg.monoFontFamily + " !important;");
    }

    var varStyle = document.getElementById("wittycode-go-interface-vars");
    if (!varStyle) {
      varStyle = document.createElement("style");
      varStyle.id = "wittycode-go-interface-vars";
      (document.head || document.documentElement).appendChild(varStyle);
    }
    varStyle.textContent = ":root, html[data-fs] {\n  " + varLines.join("\n  ") + "\n}\n";

    var z = Number(cfg.zoom) || 1.0;
    if (z < 0.8) z = 0.8;
    if (z > 1.5) z = 1.5;
    root.style.zoom = Math.abs(z - 1.0) < 0.001 ? "" : String(z);
  }

  function applyServerState(res) {
    if (!res || typeof res !== "object") return;
    if (res.settings && typeof res.settings === "object") {
      state.settings = res.settings;
    }
    if (Array.isArray(res.languages) && res.languages.length > 0) {
      state.languages = res.languages;
    }
    if (res.languageNames && typeof res.languageNames === "object") {
      state.languageNames = res.languageNames;
    }
    if (res.catalog && typeof res.catalog === "object") {
      state.catalog = res.catalog;
      LOCALE = res.catalog;
      window.__wittyDesktopLocale = res.catalog;
      window.dispatchEvent(new CustomEvent("wittycode:locale-changed", {
        detail: { language: state.settings.language, catalog: res.catalog }
      }));
    }
    applyVisuals();
  }

  function makeField(labelText, hintText, controlEl) {
    var wrap = document.createElement("div");
    wrap.className = "field";
    var label = document.createElement("div");
    label.className = "field-label";
    label.textContent = labelText;
    wrap.appendChild(label);
    if (hintText) {
      var hint = document.createElement("div");
      hint.className = "field-hint";
      hint.textContent = hintText;
      wrap.appendChild(hint);
    }
    wrap.appendChild(controlEl);
    return wrap;
  }

  function makeSeg(options, current, onPick) {
    var seg = document.createElement("div");
    seg.className = "seg";
    options.forEach(function (opt) {
      var btn = document.createElement("button");
      btn.type = "button";
      btn.className = opt.id === current ? "on" : "";
      btn.textContent = opt.label;
      btn.disabled = busy;
      btn.addEventListener("click", function () {
        if (opt.id !== current) onPick(opt.id);
      });
      seg.appendChild(btn);
    });
    return seg;
  }

  function renderPanel() {
    if (!panelEl) return;
    clearChildren(panelEl);

    var cfg = state.settings;
    var heading = document.createElement("h3");
    heading.className = "settings-section-title";
    heading.textContent = t("settings.interface.title");
    panelEl.appendChild(heading);

    // 1. Language selector (from Go core/locale SurfaceDesktop languages).
    var langOptions = (state.languages || ["en-US"]).map(function (code) {
      var names = state.languageNames || {};
      return { id: code, label: names[code] || code };
    });
    panelEl.appendChild(makeField(
      t("settings.interface.language.label"),
      t("settings.interface.language.hint"),
      makeSeg(langOptions, cfg.language, function (lang) {
        update({ language: lang });
      })
    ));

    // 2. Color Scheme (system / light / dark).
    var themeOptions = [
      { id: "system", label: t("settings.interface.theme.system") },
      { id: "light", label: t("settings.interface.theme.light") },
      { id: "dark", label: t("settings.interface.theme.dark") }
    ];
    panelEl.appendChild(makeField(
      t("settings.interface.theme.label"),
      t("settings.interface.theme.hint"),
      makeSeg(themeOptions, cfg.theme, function (theme) {
        update({ theme: theme });
      })
    ));

    // 3. Interface Font Family.
    var uiSelect = document.createElement("select");
    uiSelect.className = "witty-if-select";
    uiSelect.disabled = busy;
    UI_FONT_OPTIONS.forEach(function (opt) {
      var o = document.createElement("option");
      o.value = opt.value;
      o.textContent = t(opt.key);
      if (opt.value === (cfg.fontFamily || "")) o.selected = true;
      uiSelect.appendChild(o);
    });
    uiSelect.addEventListener("change", function () {
      update({ fontFamily: uiSelect.value });
    });
    panelEl.appendChild(makeField(
      t("settings.interface.font_family.label"),
      t("settings.interface.font_family.hint"),
      uiSelect
    ));

    // 4. Code Font Family.
    var monoSelect = document.createElement("select");
    monoSelect.className = "witty-if-select";
    monoSelect.disabled = busy;
    MONO_FONT_OPTIONS.forEach(function (opt) {
      var o = document.createElement("option");
      o.value = opt.value;
      o.textContent = t(opt.key);
      if (opt.value === (cfg.monoFontFamily || "")) o.selected = true;
      monoSelect.appendChild(o);
    });
    monoSelect.addEventListener("change", function () {
      update({ monoFontFamily: monoSelect.value });
    });
    panelEl.appendChild(makeField(
      t("settings.interface.mono_font.label"),
      t("settings.interface.mono_font.hint"),
      monoSelect
    ));

    // 5. Font Size (12px - 22px).
    var fsRow = document.createElement("div");
    fsRow.className = "witty-if-range-row";
    var fsMinus = document.createElement("button");
    fsMinus.type = "button";
    fsMinus.className = "btn small";
    fsMinus.textContent = "-";
    fsMinus.disabled = busy || cfg.fontSize <= 12;
    fsMinus.addEventListener("click", function () {
      update({ fontSize: Math.max(12, (cfg.fontSize || 15) - 1) });
    });
    var fsSlider = document.createElement("input");
    fsSlider.type = "range";
    fsSlider.min = "12";
    fsSlider.max = "22";
    fsSlider.step = "1";
    fsSlider.value = String(cfg.fontSize || 15);
    fsSlider.disabled = busy;
    var fsVal = document.createElement("span");
    fsVal.className = "witty-if-val";
    fsVal.textContent = String(cfg.fontSize || 15) + "px";
    fsSlider.addEventListener("input", function () {
      fsVal.textContent = fsSlider.value + "px";
      state.settings.fontSize = Number(fsSlider.value);
      applyVisuals();
    });
    fsSlider.addEventListener("change", function () {
      update({ fontSize: Number(fsSlider.value) });
    });
    var fsPlus = document.createElement("button");
    fsPlus.type = "button";
    fsPlus.className = "btn small";
    fsPlus.textContent = "+";
    fsPlus.disabled = busy || cfg.fontSize >= 22;
    fsPlus.addEventListener("click", function () {
      update({ fontSize: Math.min(22, (cfg.fontSize || 15) + 1) });
    });
    fsRow.appendChild(fsMinus);
    fsRow.appendChild(fsSlider);
    fsRow.appendChild(fsVal);
    fsRow.appendChild(fsPlus);
    panelEl.appendChild(makeField(
      t("settings.interface.font_size.label"),
      t("settings.interface.font_size.hint"),
      fsRow
    ));

    // 6. Zoom Scale (80% - 150%).
    var zoomPct = Math.round((cfg.zoom || 1.0) * 100);
    var zRow = document.createElement("div");
    zRow.className = "witty-if-range-row";
    var zMinus = document.createElement("button");
    zMinus.type = "button";
    zMinus.className = "btn small";
    zMinus.textContent = "-";
    zMinus.disabled = busy || zoomPct <= 80;
    zMinus.addEventListener("click", function () {
      update({ zoom: Math.max(80, zoomPct - 5) / 100 });
    });
    var zSlider = document.createElement("input");
    zSlider.type = "range";
    zSlider.min = "80";
    zSlider.max = "150";
    zSlider.step = "5";
    zSlider.value = String(zoomPct);
    zSlider.disabled = busy;
    var zVal = document.createElement("span");
    zVal.className = "witty-if-val";
    zVal.textContent = String(zoomPct) + "%";
    zSlider.addEventListener("input", function () {
      zVal.textContent = zSlider.value + "%";
      state.settings.zoom = Number(zSlider.value) / 100;
      applyVisuals();
    });
    zSlider.addEventListener("change", function () {
      update({ zoom: Number(zSlider.value) / 100 });
    });
    var zPlus = document.createElement("button");
    zPlus.type = "button";
    zPlus.className = "btn small";
    zPlus.textContent = "+";
    zPlus.disabled = busy || zoomPct >= 150;
    zPlus.addEventListener("click", function () {
      update({ zoom: Math.min(150, zoomPct + 5) / 100 });
    });
    zRow.appendChild(zMinus);
    zRow.appendChild(zSlider);
    zRow.appendChild(zVal);
    zRow.appendChild(zPlus);
    panelEl.appendChild(makeField(
      t("settings.interface.zoom.label"),
      t("settings.interface.zoom.hint"),
      zRow
    ));

    // 7. Live core/locale verification readout.
    var preview = document.createElement("div");
    preview.className = "witty-if-preview";
    var pTitle = document.createElement("div");
    pTitle.className = "witty-if-preview-title";
    pTitle.textContent = t("settings.interface.preview.label");
    var pMeta = document.createElement("div");
    pMeta.className = "witty-if-preview-meta";
    pMeta.textContent = t("settings.interface.preview.hint", {
      language: cfg.language,
      count: Object.keys(window.__wittyDesktopLocale || LOCALE).length
    });
    var pSample = document.createElement("div");
    pSample.className = "witty-if-preview-sample";
    pSample.textContent = t("settings.interface.preview.sample", {
      sample: t("provider.test.connected", { ms: 42 })
    });
    preview.appendChild(pTitle);
    preview.appendChild(pMeta);
    preview.appendChild(pSample);
    panelEl.appendChild(preview);

    // 8. Reset action + feedback notice.
    var footer = document.createElement("div");
    footer.className = "witty-if-footer";
    var resetBtn = document.createElement("button");
    resetBtn.type = "button";
    resetBtn.className = "btn small";
    resetBtn.textContent = t("settings.interface.reset");
    resetBtn.disabled = busy;
    resetBtn.addEventListener("click", function () {
      update({ reset: true });
    });
    footer.appendChild(resetBtn);
    if (notice) {
      var nEl = document.createElement("span");
      nEl.className = "witty-if-notice";
      nEl.textContent = notice;
      footer.appendChild(nEl);
    }
    panelEl.appendChild(footer);
  }

  function loadInitial() {
    if (loadedOnce) return;
    if (!envCmd()) return;
    loadedOnce = true;
    callInterface("__ui__:interface:get")
      .then(function (res) {
        if (res && res.settings) {
          applyServerState(res);
          renderPanel();
        }
      })
      .catch(function () {
        loadedOnce = false;
      });
  }

  function update(patch) {
    if (busy) return;
    busy = true;
    renderPanel();
    callInterface("__ui__:interface:set", patch)
      .then(function (res) {
        if (res && res.settings) {
          applyServerState(res);
          notice = patch && patch.reset
            ? t("settings.interface.reset_done")
            : t("settings.interface.saved", { language: state.settings.language });
        }
      })
      .catch(function (err) {
        notice = t("settings.interface.save_failed", { detail: err && err.message ? err.message : String(err) });
      })
      .finally(function () {
        busy = false;
        renderPanel();
      });
  }

  function isAppearanceTabOpen() {
    var settings = document.querySelector(".settings");
    if (!settings) return false;
    var firstNav = settings.querySelector(".settings-nav .snav");
    return !!(firstNav && firstNav.classList.contains("on"));
  }

  function ensurePanel() {
    loadInitial();
    if (!isAppearanceTabOpen()) {
      if (panelEl && panelEl.parentNode) {
        panelEl.parentNode.removeChild(panelEl);
      }
      panelEl = null;
      return;
    }
    var scroll = document.querySelector(".settings .settings-scroll");
    if (!scroll) return;
    var existing = scroll.querySelector(".witty-interface-panel");
    if (existing) {
      panelEl = existing;
      return;
    }
    panelEl = document.createElement("div");
    panelEl.className = "witty-interface-panel";
    scroll.appendChild(panelEl);
    renderPanel();
  }

  if (window.matchMedia) {
    var mq = window.matchMedia("(prefers-color-scheme: dark)");
    if (mq && typeof mq.addEventListener === "function") {
      mq.addEventListener("change", function () {
        if (state.settings.theme === "system") applyVisuals();
      });
    }
  }

  function startObserver() {
    ensureBaseStyles();
    ensurePanel();
    var bootRetries = 0;
    var bootTimer = setInterval(function () {
      bootRetries++;
      loadInitial();
      if (loadedOnce || bootRetries >= 30) {
        clearInterval(bootTimer);
      }
    }, 100);
    var observer = new MutationObserver(function () {
      ensurePanel();
      if (loadedOnce && state.settings.theme !== "system") {
        var desired = resolveThemeMode(state.settings.theme);
        if (document.documentElement.getAttribute("data-theme") !== desired) {
          document.documentElement.setAttribute("data-theme", desired);
        }
      }
    });
    observer.observe(document.documentElement, { childList: true, subtree: true, attributes: true, attributeFilter: ["data-theme"] });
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
	// Locale supplies the shared multi-surface localization router (nil initializes from settings.json).
	// Locale 提供共享的多端本地化路由器，为 nil 时按 settings.json 自动初始化。
	Locale *locale.Router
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
		return "", locale.NewError(locale.SurfaceCLI, "cli.launch.missing_legacy_root", locale.NewArg("env", EnvLegacyRoot))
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

	return "", locale.NewError(locale.SurfaceCLI, "cli.launch.missing_python", locale.NewArg("env", EnvLegacyPython))
}

// LaunchElectron starts the legacy Electron desktop window and passes the current Go
// executable as --python so Electron spawns Go as the primary stdio backend host.
func LaunchElectron(ctx context.Context, cfg Config) (int, error) {
	legacyRoot, err := ResolveLegacyRoot(cfg.LegacyRoot)
	if err != nil {
		return 1, err
	}

	router := cfg.Locale
	if router == nil {
		router = locale.MustNewRouter(ResolveLanguage(cfg.SettingsPath))
	}

	hostDir := filepath.Join(legacyRoot, "desktop", "ui")
	electronExe := filepath.Join(hostDir, "node_modules", "electron", "dist", electronBinaryName())
	entryJS := filepath.Join(hostDir, "build", "entry.js")
	if !isFile(electronExe) || !isFile(entryJS) {
		return 1, router.Error(
			locale.SurfaceCLI,
			"cli.launch.missing_electron_host",
			locale.NewArg("exe", electronExe),
			locale.NewArg("entry", entryJS),
		)
	}

	pageFile, err := resolvePageFile(cfg.PageFile, legacyRoot)
	if err != nil {
		return 1, err
	}
	patchedPage, cleanupPage, err := preparePatchedPageFile(pageFile, router)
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
		router := cfg.Locale
		if router == nil {
			router = locale.MustNewRouter(ResolveLanguage(cfg.SettingsPath))
		}
		script = renderBootstrapScript(router)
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

// ResolveLanguage reads the optional language preference from settings.json (interface.language or top-level language),
// defaulting to locale.BaseLanguage ("en-US") when unset or set to "auto".
// ResolveLanguage 从 settings.json 读取语言偏好（优先 interface.language，兼容顶层 language），未配置时默认使用基准语言 en-US。
func ResolveLanguage(settingsPath string) string {
	candidate := strings.TrimSpace(settingsPath)
	if candidate == "" {
		candidate = strings.TrimSpace(os.Getenv(EnvSettings))
	}
	if candidate == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
			candidate = filepath.Join(cfgDir, "WittyCode", "settings.json")
		}
	}
	if candidate == "" {
		return locale.BaseLanguage
	}
	raw, err := os.ReadFile(candidate)
	if err != nil {
		return locale.BaseLanguage
	}
	var doc struct {
		Language  string `json:"language"`
		Interface *struct {
			Language string `json:"language"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return locale.BaseLanguage
	}
	lang := ""
	if doc.Interface != nil {
		lang = strings.TrimSpace(doc.Interface.Language)
	}
	if lang == "" {
		lang = strings.TrimSpace(doc.Language)
	}
	if lang == "" || strings.EqualFold(lang, "auto") {
		return locale.BaseLanguage
	}
	return lang
}

// renderBootstrapScript hydrates the sidecar Python bootstrap script with Desktop catalog entries from router.
// renderBootstrapScript 将 router 中的桌面端词表注入临时 Python 引导脚本，消除侧车内硬编码提示文案。
func renderBootstrapScript(router *locale.Router) string {
	if router == nil {
		router = locale.MustNewRouter(locale.BaseLanguage)
	}
	rawCatalog, err := router.CatalogJSON(locale.SurfaceDesktop, router.Language())
	if err != nil {
		rawCatalog = []byte("{}")
	}
	quoted, err := json.Marshal(string(rawCatalog))
	if err != nil {
		quoted = []byte(`"{}"`)
	}
	return strings.Replace(bootstrapScript, "__WITTY_LOCALE_JSON__", string(quoted), 1)
}

// renderAntigravityCardScript injects the active Desktop locale JSON catalog into the Antigravity UI card script.
// renderAntigravityCardScript 将当前激活语言的桌面端词表 JSON 注入 Antigravity 卡片脚本。
func renderAntigravityCardScript(router *locale.Router) string {
	if router == nil {
		router = locale.MustNewRouter(locale.BaseLanguage)
	}
	rawCatalog, err := router.CatalogJSON(locale.SurfaceDesktop, router.Language())
	if err != nil {
		rawCatalog = []byte("{}")
	}
	return strings.Replace(antigravityCardScript, "__WITTY_DESKTOP_LOCALE__", string(rawCatalog), 1)
}

// renderInterfaceSettingsScript hydrates the Interface Settings panel script with active catalog and language list.
// renderInterfaceSettingsScript 将当前激活词表、语言标签与可用桌面语言列表注入界面设置脚本。
func renderInterfaceSettingsScript(router *locale.Router) string {
	if router == nil {
		router = locale.MustNewRouter(locale.BaseLanguage)
	}
	rawCatalog, err := router.CatalogJSON(locale.SurfaceDesktop, router.Language())
	if err != nil {
		rawCatalog = []byte("{}")
	}
	langJSON, err := json.Marshal(router.Language())
	if err != nil {
		langJSON = []byte(`"en-US"`)
	}
	langs := router.Languages(locale.SurfaceDesktop)
	langsJSON, err := json.Marshal(langs)
	if err != nil {
		langsJSON = []byte(`["en-US"]`)
	}
	langNames := make(map[string]string, len(langs))
	for _, code := range langs {
		name := router.TextIn(locale.SurfaceDesktop, code, "meta.language_name")
		if name == "meta.language_name" {
			name = code
		}
		langNames[code] = name
	}
	langNamesJSON, err := json.Marshal(langNames)
	if err != nil {
		langNamesJSON = []byte(`{}`)
	}
	out := strings.Replace(interfaceSettingsScript, "__WITTY_DESKTOP_LOCALE__", string(rawCatalog), 1)
	out = strings.Replace(out, "__WITTY_INITIAL_LANG__", string(langJSON), 1)
	out = strings.Replace(out, "__WITTY_DESKTOP_LANGS__", string(langsJSON), 1)
	out = strings.Replace(out, "__WITTY_DESKTOP_LANG_NAMES__", string(langNamesJSON), 1)
	return out
}

// preparePatchedPageFile injects the runtime Interface Settings, Antigravity ACP card, and ProviderEditor effort-filter
// scripts into a temporary copy of index.html so legacy desktop/ui_dist/index.html stays completely unmodified on disk.
// preparePatchedPageFile 将界面设置面板、Antigravity ACP 卡片与 API 思考档位过滤脚本注入 index.html 临时副本，零改动旧仓库。
func preparePatchedPageFile(origPageFile string, router *locale.Router) (string, func(), error) {
	raw, err := os.ReadFile(origPageFile)
	if err != nil {
		return "", func() {}, err
	}
	html := string(raw)
	var scripts []string
	if !strings.Contains(html, `id="wittycode-go-interface-settings"`) {
		scripts = append(scripts, renderInterfaceSettingsScript(router))
	}
	if !strings.Contains(html, `id="wittycode-go-antigravity-card"`) {
		scripts = append(scripts, renderAntigravityCardScript(router))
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
		return "", locale.NewError(locale.SurfaceCLI, "cli.launch.missing_page", locale.NewArg("path", pageFile))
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
