import { useEffect, useRef, useState } from "react";
import { desktopApi } from "../../bridge/events";
import { t } from "../../bridge/locale";
import { AlertCircle, RefreshCw, RotateCcw, Upload, Volume2 } from "lucide-react";
import type { LanguageCode, ProviderSummary, RuntimePreferences } from "../../bridge/types";
import {
  type UnifiedModelOption,
  getEffortsForModel,
  getModelAvailability,
  getModelDisplayLabel,
  isModelReachable,
  normalizeEffortKey,
} from "../../bridge/mappers";
import { SelectField, type SelectOption } from "../SelectField";
import { playNotificationSound } from "../soundPlayer";
import { type NotifyFn, SectionHeading, SegControl, SettingRow, Stepper, ToggleSwitch } from "./shared";

interface SessionsTabProps {
  lang: LanguageCode;
  prefs: RuntimePreferences;
  providers: ProviderSummary[];
  isNativeWails?: boolean;
  refreshingProviders: boolean;
  setRefreshingProviders: (next: boolean) => void;
  unifiedModelOptions: UnifiedModelOption[];
  modelOptionsWithCurrent: (current?: string, statusSuffix?: string) => UnifiedModelOption[];
  effortOptionsFor: (modelKey?: string) => SelectOption[];
  onChangePrefs: (patch: Partial<RuntimePreferences>) => void;
  onRefreshProviders?: () => Promise<void>;
  onImportAvatarNative?: () => Promise<string | null>;
  notify: NotifyFn;
}

export function SessionsTab({
  lang,
  prefs,
  providers,
  isNativeWails,
  refreshingProviders,
  setRefreshingProviders,
  unifiedModelOptions,
  modelOptionsWithCurrent,
  effortOptionsFor,
  onChangePrefs,
  onRefreshProviders,
  onImportAvatarNative,
  notify,
}: SessionsTabProps) {
  const memory = prefs.lattice ?? {limitMiB:128,dynamic:false,freePercent:10,pressure:85};
  const changeMemory = (patch: Partial<typeof memory>) => onChangePrefs({lattice:{...memory,...patch}});
  const [stats,setStats] = useState<{used:number;limit:number;pressure:boolean}>();
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const read = async () => {
      try {const next=await desktopApi.settings.memoryStats(); if (!stopped) setStats(next);}
      catch {return;}
      if (!stopped) timer=setTimeout(read,2000);
    };
    void read();
    return () => {stopped=true;clearTimeout(timer);};
  }, []);
  const avatarFileRef = useRef<HTMLInputElement>(null);
  const soundFileRefs = useRef<Record<string, HTMLInputElement | null>>({});

  return (
    <div>
      <SectionHeading>
        {lang === "zh-CN" ? "默认主代理 (Default Agent)" : "Default Agent"}
      </SectionHeading>

      <div
        className="mb-3 flex flex-wrap items-center justify-between gap-4 rounded-[10px] border p-3.5"
        style={{ background: "var(--bg-card)", borderColor: "var(--border)" }}
      >
        <div className="flex min-w-0 items-center gap-3">
          <img
            src={prefs.defaultAgentAvatar || "./image/iris_closeup.png"}
            alt={prefs.defaultAgentName || "Iris"}
            data-default-agent-avatar="true"
            className="h-12 w-12 shrink-0 rounded-full border object-cover object-[50%_15%]"
            style={{ borderColor: "var(--border-strong)", background: "var(--bg-card-soft)" }}
          />
          <div className="min-w-0 space-y-1">
            <label
              className="block text-[11px] font-medium"
              style={{ color: "var(--text-secondary)" }}
            >
              {lang === "zh-CN" ? "主代理名称（默认 Iris）" : "Agent Display Name (default Iris)"}
            </label>
            <input
              type="text"
              data-default-agent-name="true"
              value={prefs.defaultAgentName}
              maxLength={40}
              onChange={(e) => onChangePrefs({ defaultAgentName: e.target.value })}
              placeholder="Iris"
              className="h-[30px] w-[196px] rounded-[6px] border px-2.5 text-[12.5px] font-medium outline-none"
              style={{
                background: "var(--bg-card-soft)",
                borderColor: "var(--border-strong)",
                color: "var(--text-primary)",
              }}
            />
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <input
            ref={avatarFileRef}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif,.png,.jpg,.jpeg,.webp,.gif"
            className="hidden"
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) {
                const reader = new FileReader();
                reader.onload = () => {
                  if (typeof reader.result === "string") {
                    onChangePrefs({ defaultAgentAvatar: reader.result });
                    notify(
                      lang === "zh-CN"
                        ? `已更换主代理头像：${file.name}`
                        : `Updated agent avatar: ${file.name}`,
                    );
                  }
                };
                reader.readAsDataURL(file);
              }
              e.target.value = "";
            }}
          />
          <button
            type="button"
            onClick={async () => {
              if (isNativeWails && onImportAvatarNative) {
                try {
                  const imported = await onImportAvatarNative();
                  if (imported) {
                    notify(
                      lang === "zh-CN"
                        ? "已导入自定义头像（支持动态 GIF）"
                        : "Custom agent avatar imported",
                    );
                  }
                } catch (err) {
                  notify(String(err instanceof Error ? err.message : err), "error");
                }
                return;
              }
              avatarFileRef.current?.click();
            }}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1.5 rounded-[7px] border px-3 py-1.5 text-[12px] font-medium"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border-strong)",
              color: "var(--text-primary)",
            }}
          >
            <Upload className="h-3.5 w-3.5" />
            <span>{lang === "zh-CN" ? "更换头像 (含 GIF)" : "Choose Avatar / GIF"}</span>
          </button>
          <button
            type="button"
            onClick={() => {
              onChangePrefs({
                defaultAgentName: "Iris",
                defaultAgentAvatar: "",
              });
              notify(
                lang === "zh-CN"
                  ? "已恢复默认主代理 Iris"
                  : "Restored default agent Iris",
              );
            }}
            className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[7px] border px-2.5 py-1.5 text-[12px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          >
            <RotateCcw className="h-3.5 w-3.5" />
            <span>{lang === "zh-CN" ? "恢复默认" : "Reset"}</span>
          </button>
        </div>
      </div>

      <SectionHeading>
        {lang === "zh-CN" ? "新会话默认值" : "New Session Defaults"}
      </SectionHeading>

      {(() => {
        const hasAnyAvailable = unifiedModelOptions.length > 0;
        const savedDefault = (prefs.defaultModel || "").trim();
        const savedAvail = getModelAvailability(
          providers,
          savedDefault,
          prefs.hiddenModels,
          lang,
        );
        const savedDefaultUnavailable = Boolean(
          savedDefault && !isModelReachable(providers, savedDefault, prefs.hiddenModels),
        );
        const savedDefaultManuallyOff =
          savedDefaultUnavailable &&
          (savedAvail.kind === "disabled" || savedAvail.kind === "hidden");
        const savedDefaultBroken = savedDefaultUnavailable && !savedDefaultManuallyOff;
        // Situation A (some providers healthy, saved default unavailable): keep showing the saved model with an explicit unavailable marker rather than silently jumping to another model.
        // Situation B (zero available models anywhere): display "(No available models)".
        const displayedDefaultModel = hasAnyAvailable ? savedDefault : "";
        const defaultStatusSuffix = savedDefaultUnavailable
          ? savedDefaultManuallyOff
            ? savedAvail.kind === "disabled"
              ? lang === "zh-CN"
                ? "已停用"
                : "Disabled"
              : lang === "zh-CN"
                ? "已隐藏"
                : "Hidden"
            : lang === "zh-CN"
              ? "不可用"
              : "Unavailable"
          : undefined;
        const defaultOptions = !hasAnyAvailable
          ? [
              {
                value: "",
                label:
                  lang === "zh-CN" ? "（当前无可用模型）" : "(No available models)",
              },
            ]
          : modelOptionsWithCurrent(savedDefault, defaultStatusSuffix);
        return (
          <>
            <SettingRow label={lang === "zh-CN" ? "默认模型" : "Default Model"}>
              <div className="flex items-center gap-2">
                <SelectField
                  value={displayedDefaultModel}
                  disabled={!hasAnyAvailable}
                  onChange={(defaultModel) => {
                    if (!defaultModel) return;
                    const effs = getEffortsForModel(
                      providers,
                      defaultModel,
                      prefs.disabledModelEfforts,
                    );
                    const nextEff = effs.includes(normalizeEffortKey(prefs.defaultEffort))
                      ? normalizeEffortKey(prefs.defaultEffort)
                      : effs[Math.min(1, effs.length - 1)] || "medium";
                    onChangePrefs({ defaultModel, defaultEffort: nextEff });
                  }}
                  options={defaultOptions}
                  className="h-[32px] min-w-[240px] rounded-[7px]"
                  style={
                    hasAnyAvailable && savedDefaultBroken
                      ? {
                          borderColor: "rgba(209, 59, 75, 0.48)",
                          color: "var(--status-err)",
                        }
                      : undefined
                  }
                />
                {hasAnyAvailable && savedDefaultBroken && (
                  <AlertCircle
                    className="h-4 w-4 shrink-0"
                    style={{ color: "var(--status-err)" }}
                  />
                )}
              </div>
            </SettingRow>

            {savedDefaultUnavailable && (
              <div
                data-default-model-warning="true"
                className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border px-3 py-2 text-[11.5px]"
                style={
                  savedDefaultBroken
                    ? {
                        background: "var(--status-err-bg)",
                        borderColor: "rgba(209, 59, 75, 0.28)",
                        color: "var(--status-err)",
                      }
                    : {
                        background: "var(--bg-card-soft)",
                        borderColor: "var(--border)",
                        color: "var(--text-secondary)",
                      }
                }
              >
                <span className="flex min-w-0 items-center gap-1.5">
                  {savedDefaultBroken && <AlertCircle className="h-3.5 w-3.5 shrink-0" />}
                  <span>
                    {savedAvail.reason ||
                      (lang === "zh-CN"
                        ? `默认模型「${getModelDisplayLabel(providers, savedDefault)}」当前不可用，选择该模型时将拦截发送。`
                        : `Default model "${getModelDisplayLabel(providers, savedDefault)}" is unavailable and sending is blocked until restored or switched.`)}
                  </span>
                </span>
                {onRefreshProviders && (
                  <button
                    type="button"
                    disabled={refreshingProviders}
                    onClick={async () => {
                      setRefreshingProviders(true);
                      try {
                        await onRefreshProviders();
                      } finally {
                        setRefreshingProviders(false);
                      }
                    }}
                    className="calm-ctl inline-flex shrink-0 cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      background: "var(--bg-card)",
                      borderColor: "var(--border-strong)",
                      color: "var(--text-primary)",
                    }}
                  >
                    <RefreshCw className={`h-3 w-3${refreshingProviders ? " animate-spin" : ""}`} />
                    <span>{lang === "zh-CN" ? "重新检测" : "Retry"}</span>
                  </button>
                )}
              </div>
            )}

            <SettingRow label={lang === "zh-CN" ? "默认推理档位" : "Default Reasoning Effort"}>
              {(() => {
                if (!displayedDefaultModel || savedDefaultUnavailable) {
                  return (
                    <span className="text-[12px]" style={{ color: "var(--text-faint)" }}>
                      —
                    </span>
                  );
                }
                const opts = effortOptionsFor(displayedDefaultModel);
                const cur =
                  normalizeEffortKey(prefs.defaultEffort) || opts[0]?.value || "medium";
                if (opts.length > 4) {
                  return (
                    <SelectField
                      value={cur}
                      onChange={(defaultEffort) => onChangePrefs({ defaultEffort })}
                      options={opts}
                      className="h-[32px] min-w-[168px] rounded-[7px]"
                    />
                  );
                }
                return (
                  <SegControl
                    value={cur}
                    onChange={(defaultEffort) => onChangePrefs({ defaultEffort })}
                    options={opts.map((o) => ({ id: o.value, label: o.label }))}
                  />
                );
              })()}
            </SettingRow>
          </>
        );
      })()}

      <SettingRow
        label={lang === "zh-CN" ? "默认权限策略" : "Default Permission Mode"}
        hint={
          lang === "zh-CN"
            ? "Ask/Auto 按命令与路径审批；Full 档不询问（首次启用需风险确认解锁）。"
            : "Ask/Auto prompt on risky or out-of-project actions; Full runs without asking (requires one-time risk unlock)."
        }
      >
        <SegControl
          value={prefs.defaultPermission}
          onChange={(defaultPermission) => onChangePrefs({ defaultPermission })}
          options={[
            { id: "ask", label: "Ask" },
            { id: "auto", label: "Auto" },
            { id: "full", label: "Full" },
          ]}
        />
      </SettingRow>

      <SectionHeading>
        {lang === "zh-CN" ? "会话行为与上下文治理" : "Session Behavior & Context Governance"}
      </SectionHeading>

      <SettingRow
        label={lang === "zh-CN" ? "启动会话行为" : "On Startup"}
        hint={
          lang === "zh-CN"
            ? "选择打开软件时进入空白新对话，还是恢复退出前最后选中的会话。"
            : "Start with a blank new session or restore your last selected session."
        }
      >
        <SegControl
          value={prefs.startupBehavior}
          onChange={(startupBehavior) => onChangePrefs({ startupBehavior })}
          options={[
            { id: "blank-new", label: lang === "zh-CN" ? "空白新对话" : "Blank New" },
            { id: "restore-last", label: lang === "zh-CN" ? "记忆上次会话" : "Restore Last" },
          ]}
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "运行中按 Enter" : "Enter While Running"}
        hint={lang === "zh-CN" ? "Ctrl+Enter 执行另一种行为。" : "Ctrl+Enter performs the opposite action."}
      >
        <SegControl
          value={prefs.followUpMode}
          onChange={(followUpMode) => onChangePrefs({ followUpMode })}
          options={[
            { id: "queue", label: lang === "zh-CN" ? "排队" : "Queue" },
            { id: "steer", label: lang === "zh-CN" ? "立即引导" : "Steer Immediately" },
          ]}
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "图片最大上传像素" : "Max Image Upload Size"}
        hint={
          lang === "zh-CN"
            ? "按长边等比缩放后再由后端编码上传；弱网或慢代理可下调至 1280px / 1024px。"
            : "Scales the longest image edge on the Go backend before upload; lower on slow links."
        }
      >
        <SelectField
          value={String(prefs.maxImageSide ?? 2048)}
          onChange={(v) => onChangePrefs({ maxImageSide: Number(v) || 2048 })}
          options={[
            { value: "2048", label: lang === "zh-CN" ? "2048px（默认 · 高清）" : "2048px (Default · HD)" },
            { value: "1568", label: lang === "zh-CN" ? "1568px（均衡）" : "1568px (Balanced)" },
            { value: "1280", label: lang === "zh-CN" ? "1280px（弱网 / 慢代理）" : "1280px (Slow Link)" },
            { value: "1024", label: lang === "zh-CN" ? "1024px（极速省流）" : "1024px (Fastest)" },
            { value: "-1", label: lang === "zh-CN" ? "原图不缩放（仅限上游硬顶）" : "Original (Cap Only)" },
          ]}
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "单附件最大体积" : "Max Attachment Size"}
        hint={
          lang === "zh-CN"
            ? "默认 20 MB，最高 80 MB（严格低于上游直传硬顶防拒收）；适用于图片、视频、文档与代码附件。"
            : "Default 20 MB, capped at 80 MB (safely below upstream inline payload ceilings); applies to images, videos, docs, and code."
        }
      >
        <Stepper
          value={Math.max(5, Math.min(80, Math.round(prefs.maxAttachmentMB ?? 20)))}
          min={5}
          max={80}
          step={5}
          suffix=" MB"
          onChange={(maxAttachmentMB) =>
            onChangePrefs({ maxAttachmentMB: Math.max(5, Math.min(80, Math.round(maxAttachmentMB))) })
          }
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "自动压缩上下文" : "Auto-Compact Context"}
        hint={
          lang === "zh-CN"
            ? "接近上下文窗口上限时由目标模型生成摘要，完整胶囊分片保留在本地。"
            : "Summarizes older context near the window cap while preserving complete JSONL capsule shards locally."
        }
      >
        <ToggleSwitch
          checked={prefs.compactAuto}
          onChange={(compactAuto) => onChangePrefs({ compactAuto })}
          ariaLabel="Auto-compact context"
        />
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "按模型长上下文阈值管理窗口" : "Use the model’s long-context threshold"}
        hint={lang === "zh-CN"
          ? "用模型提供的较小阈值显示窗口并计算压缩预算。未提供阈值的模型保持原窗口。"
          : "Use the lower model threshold for usage and compression budgets when available."}
      >
        <ToggleSwitch
          checked={prefs.useLongContextThreshold}
          onChange={(useLongContextThreshold) => onChangePrefs({ useLongContextThreshold })}
          ariaLabel="Use the model long-context threshold"
        />
      </SettingRow>

      {prefs.compactAuto && (
        <SettingRow
          label={lang === "zh-CN" ? "压缩触发阈值" : "Compact Threshold"}
          hint={lang === "zh-CN" ? "上下文窗口的 50–95%，默认 85%。" : "50–95% of context window (default 85%)."}
        >
          <Stepper
            value={prefs.compactAt}
            min={50}
            max={95}
            step={5}
            suffix="%"
            onChange={(compactAt) => onChangePrefs({ compactAt })}
          />
        </SettingRow>
      )}

      <SettingRow
        label={lang === "zh-CN" ? "精简旧工具参数与附件" : "Shorten older tool arguments and attachments"}
        hint={
          lang === "zh-CN"
            ? "保留最近轮次原文。更早的大参数和可读附件保留定位信息，运行日志仅按需读取。"
            : "Keep recent turns intact and reference older large arguments and readable attachments."
        }
      >
        <ToggleSwitch
          checked={prefs.maskAuto}
          onChange={(maskAuto) => onChangePrefs({ maskAuto })}
          ariaLabel="Mask old tool outputs"
        />
      </SettingRow>

      {prefs.maskAuto && (
        <>
          <SettingRow
            label={lang === "zh-CN" ? "原样保留轮数" : "Keep Recent Turns Unmasked"}
            hint={lang === "zh-CN" ? "0–5 轮，默认 1。" : "0–5 recent turns (default 1)."}
          >
            <Stepper
              value={prefs.maskKeep}
              min={0}
              max={5}
              onChange={(maskKeep) => onChangePrefs({ maskKeep })}
            />
          </SettingRow>
        </>
      )}

      {/* #25 Max Steps per Turn: Default OFF, gated by aligned ToggleSwitch + uniform --bg-card-soft Stepper */}
      <SettingRow
        label={lang === "zh-CN" ? "单轮步数上限 (P4+)" : "Max Steps per Turn (P4+)"}
        hint={
          lang === "zh-CN"
            ? "默认关闭；配置已落盘，将在 Phase 4 本地工具循环上线后限制单轮最大迭代次数。"
            : "Disabled by default; saved now and enforced once the Phase 4 local tool harness loop is active."
        }
      >
        <div className="flex items-center gap-3">
          <ToggleSwitch
            checked={prefs.maxStepsEnabled}
            onChange={(maxStepsEnabled) => onChangePrefs({ maxStepsEnabled })}
            ariaLabel="Enable Max Steps per Turn"
          />
          {prefs.maxStepsEnabled && (
            <Stepper
              value={prefs.maxSteps}
              min={1}
              max={500}
              step={10}
              onChange={(maxSteps) => onChangePrefs({ maxSteps })}
            />
          )}
        </div>
      </SettingRow>

      <SettingRow
        label={lang === "zh-CN" ? "同时打开会话上限 (P4+)" : "Max Open Sessions (P4+)"}
        hint={
          lang === "zh-CN"
            ? "配置已落盘，后续阶段自动折叠超出上限的最久未用会话标签。"
            : "Saved now; auto-collapses least recently used idle tabs in Phase 4+ (1–16)."
        }
      >
        <Stepper
          value={prefs.maxOpenSessions}
          min={1}
          max={16}
          onChange={(maxOpenSessions) => onChangePrefs({ maxOpenSessions })}
        />
      </SettingRow>


      <SectionHeading>{t(lang,"settings.lattice.title")}</SectionHeading>
      <SettingRow label={t(lang,"settings.lattice.cap")} hint={stats ? t(lang,"settings.lattice.stats",{used:(stats.used/1048576).toFixed(1),cap:Math.floor(stats.limit/1048576)}) : undefined}>
        <Stepper editableLabel={t(lang,"settings.lattice.cap")} value={memory.limitMiB} min={128} max={1048576} step={128} suffix=" MiB" onChange={limitMiB=>changeMemory({limitMiB})}/>
      </SettingRow>
      <SettingRow label={t(lang,"settings.lattice.free")}>
        <ToggleSwitch checked={memory.dynamic} onChange={dynamic=>changeMemory({dynamic})} ariaLabel={t(lang,"settings.lattice.free")}/>
      </SettingRow>
      {memory.dynamic && <SettingRow label={t(lang,"settings.lattice.ratio")}>
        <Stepper value={memory.freePercent} min={1} max={100} suffix="%" onChange={freePercent=>changeMemory({freePercent})}/>
      </SettingRow>}
      <SettingRow label={t(lang,"settings.lattice.pressure")}>
        <Stepper value={memory.pressure} min={11} max={100} suffix="%" onChange={pressure=>changeMemory({pressure})}/>
      </SettingRow>
      <SectionHeading>{lang === "zh-CN" ? "重连设置 (P4+)" : "Auto-Reconnect (P4+)"}</SectionHeading>
      <SettingRow
        label={lang === "zh-CN" ? "重连间隔（秒）" : "Reconnect Interval (seconds)"}
        hint={lang === "zh-CN" ? "正文请求遇到 HTTP 502 时的重试等待间隔。" : "Delay before retrying HTTP 502 responses."}
      >
        <Stepper
          value={prefs.reconnectIntervalSec}
          min={1}
          max={60}
          suffix="s"
          onChange={(reconnectIntervalSec) => onChangePrefs({ reconnectIntervalSec })}
        />
      </SettingRow>

      <SettingRow label={lang === "zh-CN" ? "重连次数上限" : "Max Reconnect Retries"}>
        <Stepper
          value={prefs.reconnectLimit}
          min={0}
          max={10}
          onChange={(reconnectLimit) => onChangePrefs({ reconnectLimit })}
        />
      </SettingRow>

      <SectionHeading>{lang === "zh-CN" ? "提示音设置" : "Notification Sounds"}</SectionHeading>

      <SettingRow
        label={lang === "zh-CN" ? "启用提示音" : "Enable Notification Sounds"}
        hint={lang === "zh-CN" ? "问题、完成与错误支持自定义本地 WAV / MP3 音效。" : "Distinct chimes for question, completion, and error events."}
      >
        <ToggleSwitch
          checked={prefs.soundEnabled}
          onChange={(soundEnabled) => onChangePrefs({ soundEnabled })}
          ariaLabel="Enable sounds"
        />
      </SettingRow>

      {/* #18/#19/#26 Sound Rows using real bundled legacy WAV chimes with Customize, Reset, and crisp Preview */}
      {(
        [
          ["question", "soundQuestion", "./sound/question.wav", lang === "zh-CN" ? "等待确认 / 提问" : "Question / Approval"],
          ["complete", "soundComplete", "./sound/complete.wav", lang === "zh-CN" ? "任务完成" : "Turn Complete"],
          ["error", "soundError", "./sound/error.wav", lang === "zh-CN" ? "执行错误" : "Error / Disconnect"],
        ] as const
      ).map(([kind, field, defPath, label]) => (
        <div
          key={kind}
          className="flex flex-wrap items-center justify-between gap-2.5 border-b py-2.5 last:border-b-0"
          style={{ borderColor: "var(--border)" }}
        >
          <span className="w-36 shrink-0 text-[12px] font-medium" style={{ color: "var(--text-primary)" }}>
            {label}
          </span>
          <input
            type="text"
            value={
              prefs[field].startsWith("data:")
                ? lang === "zh-CN"
                  ? "已导入自定义音频"
                  : "Custom Audio Clip"
                : prefs[field]
            }
            readOnly
            className="font-code min-w-0 flex-1 rounded-[6px] border px-2.5 py-1 text-[11.5px]"
            style={{
              background: "var(--bg-card-soft)",
              borderColor: "var(--border)",
              color: "var(--text-secondary)",
            }}
          />
          <input
            ref={(el) => {
              soundFileRefs.current[kind] = el;
            }}
            type="file"
            accept=".wav,.mp3,.ogg,audio/*"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) {
                const reader = new FileReader();
                reader.onload = () => {
                  const res = typeof reader.result === "string" ? reader.result : f.name;
                  onChangePrefs({ [field]: res });
                  notify(`${label}: ${f.name}`);
                };
                reader.readAsDataURL(f);
              }
              e.target.value = "";
            }}
          />
          <div className="flex shrink-0 items-center gap-1.5">
            <button
              type="button"
              onClick={() => soundFileRefs.current[kind]?.click()}
              className="calm-ctl cursor-pointer rounded-[6px] border px-2.5 py-1 text-[11.5px] font-medium"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--accent-ink)",
              }}
            >
              {lang === "zh-CN" ? "自定义..." : "Customize..."}
            </button>
            <button
              type="button"
              onClick={() => onChangePrefs({ [field]: defPath })}
              className="calm-ctl cursor-pointer rounded-[6px] border px-2 py-1 text-[11.5px]"
              style={{
                background: "var(--bg-card-soft)",
                borderColor: "var(--border)",
                color: "var(--text-secondary)",
              }}
            >
              {lang === "zh-CN" ? "默认" : "Default"}
            </button>
            <button
              type="button"
              disabled={!prefs.soundEnabled}
              onClick={() => playNotificationSound(kind, prefs[field])}
              className="calm-ctl inline-flex cursor-pointer items-center gap-1 rounded-[6px] border px-2.5 py-1 text-[11.5px] disabled:opacity-40"
              style={{
                background: "var(--bg-card)",
                borderColor: "var(--border-strong)",
                color: "var(--text-primary)",
              }}
            >
              <Volume2 className="h-3.5 w-3.5" />
              <span>{lang === "zh-CN" ? "试听" : "Preview"}</span>
            </button>
          </div>
        </div>
      ))}
    </div>
  );
}
