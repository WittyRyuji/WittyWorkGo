/*
    WITTYCODE APPLICATION

	Consolidated white-box unit tests for Layer 0 package core

    File    : core/core_test.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:10
	Note	: Verifies WittyDomain/WittyKind, DataWitty/DataSequence, ID codecs, DataLocal paths, and Settings IO.
*/

package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// region Domain, Kind & DataWitty Envelope Tests ---------------------------

// TestWittyDomainAndKindValidation verifies 0..64 domain bounds and 1,000-slot kind mapping.
// TestWittyDomainAndKindValidation 验证 0..64 业务域边界以及每域 1,000 槽位的事件类型映射。
func TestWittyDomainAndKindValidation(t *testing.T) {
	domainCases := []struct {
		name    string
		domain  WittyDomain
		wantStr string
		wantErr bool
	}{
		{name: "system", domain: DomainSystem, wantStr: "system"},
		{name: "model", domain: DomainModel, wantStr: "model"},
		{name: "session", domain: DomainSession, wantStr: "session"},
		{name: "capsule", domain: DomainCapsule, wantStr: "capsule"},
		{name: "cloud", domain: DomainCloud, wantStr: "cloud"},
		{name: "plan_max", domain: DomainPlan, wantStr: "plan"},
		{name: "out_of_cap", domain: WittyDomain(65), wantStr: "domain_65", wantErr: true},
	}

	for _, tc := range domainCases {
		t.Run(tc.name, func(t *testing.T) {
			err := WittyDomainValidate(tc.domain)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidDomain) {
					t.Fatalf("WittyDomainValidate(%d) = %v, want ErrInvalidDomain", tc.domain, err)
				}
			} else if err != nil {
				t.Fatalf("WittyDomainValidate(%d) unexpected err: %v", tc.domain, err)
			}
			if tc.domain.String() != tc.wantStr {
				t.Fatalf("WittyDomain(%d).String() = %q, want %q", tc.domain, tc.domain.String(), tc.wantStr)
			}
		})
	}

	if got := WittyKindToDomain(KindModelTextDelta); got != DomainModel {
		t.Fatalf("WittyKindToDomain(KindModelTextDelta) = %v, want DomainModel", got)
	}
	if got := WittyKindToDomain(KindSessionTurnDone); got != DomainSession {
		t.Fatalf("WittyKindToDomain(KindSessionTurnDone) = %v, want DomainSession", got)
	}
	if got := WittyKindToDomain(KindCapsuleShardRolled); got != DomainCapsule {
		t.Fatalf("WittyKindToDomain(KindCapsuleShardRolled) = %v, want DomainCapsule", got)
	}
	if err := WittyKindValidate(0); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("WittyKindValidate(0) = %v, want ErrInvalidKind", err)
	}
	if err := WittyKindValidate(WittyKind(65000)); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("WittyKindValidate(65000) = %v, want ErrInvalidKind", err)
	}
}

// TestDataWittyAndSequence verifies envelope validation, DataEmitterFunc, and concurrent monotonic sequence generation.
// TestDataWittyAndSequence 验证事件信封合法性校验、函数适配器以及并发单调递增发号器。
func TestDataWittyAndSequence(t *testing.T) {
	sid, err := NewSessionID()
	if err != nil {
		t.Fatalf("NewSessionID: %v", err)
	}

	seq := NewDataSequence()
	const workers = 8
	const perWorker = 25
	seen := make(chan uint32, workers*perWorker)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				evt, nextErr := seq.Next(KindSessionTurnStart, sid, "ok")
				if nextErr != nil {
					t.Errorf("seq.Next: %v", nextErr)
					return
				}
				if evt.Domain != DomainSession || evt.SessionID != sid || evt.Timestamp == 0 {
					t.Errorf("unexpected envelope: %+v", evt)
					return
				}
				seen <- evt.Seq
			}
		}()
	}
	wg.Wait()
	close(seen)

	unique := make(map[uint32]struct{}, workers*perWorker)
	for n := range seen {
		if _, dup := unique[n]; dup {
			t.Fatalf("duplicate seq %d", n)
		}
		unique[n] = struct{}{}
	}
	if len(unique) != workers*perWorker {
		t.Fatalf("unique count = %d, want %d", len(unique), workers*perWorker)
	}

	// Mismatched domain vs kind must fail DataWittyValidate.
	bad := DataWitty{Seq: 1, Kind: KindModelTextDelta, Domain: DomainSession, SessionID: sid}
	if err := DataWittyValidate(bad); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("DataWittyValidate mismatch = %v, want ErrInvalidEnvelope", err)
	}
	badSID := DataWitty{Seq: 1, Kind: KindSessionTurnStart, Domain: DomainSession, SessionID: SessionID("../escape")}
	if err := DataWittyValidate(badSID); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("DataWittyValidate bad sid = %v, want ErrInvalidEnvelope", err)
	}

	var emitted DataWitty
	emitter := DataEmitterFunc(func(_ context.Context, evt DataWitty) error {
		emitted = evt
		return nil
	})
	evt, err := NewDataWitty(KindSystemNotice, "", 1, "ready")
	if err != nil {
		t.Fatalf("NewDataWitty: %v", err)
	}
	if err := emitter.Emit(context.Background(), evt); err != nil {
		t.Fatalf("emitter.Emit: %v", err)
	}
	if emitted.Kind != KindSystemNotice || emitted.Domain != DomainSystem {
		t.Fatalf("emitted = %+v", emitted)
	}
}

//endregion -----------------------------------------------------------------
// region ID Codecs & Date Bucket Tests -------------------------------------

// TestIDCodecsAndDates verifies generation, parsing, and rejection of malformed or traversal IDs and dates.
// TestIDCodecsAndDates 验证全部 ID 生成、解析与非法/路径穿越输入及日期分桶拦截。
func TestIDCodecsAndDates(t *testing.T) {
	sid, err := NewSessionID()
	if err != nil || SessionIDValidate(sid) != nil {
		t.Fatalf("NewSessionID = (%q, %v)", sid, err)
	}
	if parsed, err := SessionIDParse(" " + string(sid) + "\n"); err != nil || parsed != sid {
		t.Fatalf("SessionIDParse = (%q, %v)", parsed, err)
	}

	pid, err := NewProjectID()
	if err != nil || ProjectIDValidate(pid) != nil {
		t.Fatalf("NewProjectID = (%q, %v)", pid, err)
	}
	if parsed, err := ProjectIDParse(string(pid)); err != nil || parsed != pid {
		t.Fatalf("ProjectIDParse = (%q, %v)", parsed, err)
	}

	wid, err := NewWorkspaceID()
	if err != nil || WorkspaceIDValidate(wid) != nil {
		t.Fatalf("NewWorkspaceID = (%q, %v)", wid, err)
	}
	if parsed, err := WorkspaceIDParse(string(wid)); err != nil || parsed != wid {
		t.Fatalf("WorkspaceIDParse = (%q, %v)", parsed, err)
	}

	mid, err := NewMemoryID()
	if err != nil || MemoryIDValidate(mid) != nil {
		t.Fatalf("NewMemoryID = (%q, %v)", mid, err)
	}
	if parsed, err := MemoryIDParse(string(mid)); err != nil || parsed != mid {
		t.Fatalf("MemoryIDParse = (%q, %v)", parsed, err)
	}

	uid, err := NewUserID()
	if err != nil || UserIDValidate(uid) != nil {
		t.Fatalf("NewUserID = (%q, %v)", uid, err)
	}
	if parsed, err := UserIDParse(string(uid)); err != nil || parsed != uid {
		t.Fatalf("UserIDParse = (%q, %v)", parsed, err)
	}

	badSIDs := []string{"", "ABCD-1234-5678", "a7k2-m9p4", "a7k2_m9p4_x3q8", "../a7k2-m9p4-x3", "a7k2-m9p4-x3q!"}
	for _, raw := range badSIDs {
		if _, err := SessionIDParse(raw); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("SessionIDParse(%q) = %v, want ErrInvalidID", raw, err)
		}
	}
	if _, err := ProjectIDParse("A123-4567"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("uppercase ProjectID should fail")
	}
	if _, err := MemoryIDParse("ab123"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("5-char MemoryID should fail")
	}
	if _, err := UserIDParse("ab12-567"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("hyphenated UserID should fail")
	}

	sample := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	day := DayFormat(sample)
	if day != "261214" || DayValidate(day) != nil {
		t.Fatalf("DayFormat = %q", day)
	}
	if err := DayValidate("260230"); !errors.Is(err, ErrInvalidDay) {
		t.Fatalf("invalid calendar date 260230 should fail, got %v", err)
	}
	logDay := LogDayFormat(sample)
	if logDay != "20261214" || LogDayValidate(logDay) != nil {
		t.Fatalf("LogDayFormat = %q", logDay)
	}
	if err := LogDayValidate("20261301"); !errors.Is(err, ErrInvalidDay) {
		t.Fatalf("invalid log date 20261301 should fail, got %v", err)
	}
}

//endregion -----------------------------------------------------------------
// region DataLocal Paths & MAX_PATH Budget Tests ---------------------------

// TestDataLocalLayoutAndBudget verifies base dir creation, typed path safety, and the 44-char relative path budget.
// TestDataLocalLayoutAndBudget 验证 6 个单数目录初始化、强类型路径安全校验及 44 字符最长相对路径预算。
func TestDataLocalLayoutAndBudget(t *testing.T) {
	if _, err := NewDataLocal("   "); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty NewDataLocal err = %v, want ErrInvalidPath", err)
	}

	root := filepath.Join(t.TempDir(), "WittyCode")
	dl, err := NewDataLocal(root)
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}
	if err := dl.EnsureBaseDirs(); err != nil {
		t.Fatalf("EnsureBaseDirs: %v", err)
	}

	for _, dir := range []string{dl.AuthDir(), dl.CacheDir(), dl.SessionRootDir(), dl.ProjectRootDir(), dl.MemoryRootDir(), dl.LogDir(), dl.WorkspaceRootDir()} {
		info, statErr := os.Stat(dir)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("expected base dir %s to exist", dir)
		}
	}

	sid := SessionID("a7k2-m9p4-x3q8")
	pid := ProjectID("p1a2-b3c4")
	mid := MemoryID("ax82")

	ctxPath, err := dl.SessionCurrentContext(sid)
	if err != nil {
		t.Fatalf("SessionCurrentContext: %v", err)
	}
	rel, err := filepath.Rel(dl.Root(), ctxPath)
	if err != nil {
		t.Fatalf("filepath.Rel: %v", err)
	}
	if len(rel) > 44 {
		t.Fatalf("relative path %q length = %d, exceeds locked 44-char budget", rel, len(rel))
	}

	if defRel, err := filepath.Rel(dl.Root(), dl.DefaultWorkspaceDir()); err != nil || filepath.ToSlash(defRel) != "workspace/default" {
		t.Fatalf("DefaultWorkspaceDir rel = (%q, %v), want workspace/default", defRel, err)
	}
	if err := ProjectIDValidate(DefaultProjectID); err != nil {
		t.Fatalf("DefaultProjectID %q must pass ProjectIDValidate: %v", DefaultProjectID, err)
	}
	if overPath, err := dl.SessionHotCacheOversize(sid); err != nil || filepath.Base(overPath) != "hot_cache_oversize.json" {
		t.Fatalf("SessionHotCacheOversize = (%q, %v)", overPath, err)
	}
	if _, err := dl.SessionHotCacheOversize(SessionID("../escape")); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("SessionHotCacheOversize traversal err = %v, want ErrInvalidID", err)
	}

	attPath, err := dl.CacheAttachmentFile("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("CacheAttachmentFile: %v", err)
	}
	attRel, err := filepath.Rel(dl.Root(), attPath)
	if err != nil || filepath.ToSlash(attRel) != "cache/attachment/0123456789abcdef.txt" || len(attRel) != 37 {
		t.Fatalf("CacheAttachmentFile rel = (%q, len=%d, err=%v), want cache/attachment/0123456789abcdef.txt (37 chars)", attRel, len(attRel), err)
	}
	if _, err := dl.CacheAttachmentFile("../escape01234567"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("CacheAttachmentFile traversal err = %v, want ErrInvalidPath", err)
	}
	if _, err := dl.CacheAttachmentFile("short"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("CacheAttachmentFile short hash err = %v, want ErrInvalidPath", err)
	}

	shardPath, err := dl.SessionContextShard(sid, 7)
	if err != nil || !strings.HasSuffix(shardPath, filepath.Join("session", string(sid), "context.0007.jsonl")) {
		t.Fatalf("SessionContextShard = (%q, %v)", shardPath, err)
	}
	if _, err := dl.ProjectMetaFile(pid); err != nil {
		t.Fatalf("ProjectMetaFile: %v", err)
	}
	if notePath, err := dl.MemoryNoteFile("261214", mid); err != nil || !strings.HasSuffix(notePath, filepath.Join("memory", "261214", "mem.ax82.md")) {
		t.Fatalf("MemoryNoteFile = (%q, %v)", notePath, err)
	}
	if errLog, err := dl.LogErrorFile("20261214", 0); err != nil || !strings.HasSuffix(errLog, filepath.Join("log", "error.20261214.0000.log")) {
		t.Fatalf("LogErrorFile = (%q, %v)", errLog, err)
	}

	// Path traversal via invalid IDs must always be rejected.
	if _, err := dl.SessionDir(SessionID("../../etc")); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("traversal SessionDir err = %v, want ErrInvalidID", err)
	}
	if _, err := dl.MemoryAssetDir("../261214"); !errors.Is(err, ErrInvalidDay) {
		t.Fatalf("traversal MemoryAssetDir err = %v, want ErrInvalidDay", err)
	}
}

//endregion -----------------------------------------------------------------
// region Settings, Workspace & ProjectMeta Persistence Tests ---------------

// TestSettingsWorkspaceAndProjectMetaIO verifies defaults, clamping, unknown-key preservation, and atomic roundtrips.
// TestSettingsWorkspaceAndProjectMetaIO 验证默认设置（en-US）、越界裁剪、未知旧字段保留及工作区/项目元数据读写。
func TestSettingsWorkspaceAndProjectMetaIO(t *testing.T) {
	dl, err := NewDataLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewDataLocal: %v", err)
	}

	// Missing settings.json returns en-US defaults.
	def, err := LoadSettings(dl.SettingsFile())
	if err != nil {
		t.Fatalf("LoadSettings missing: %v", err)
	}
	if def.Interface.Language != DefaultLanguage || def.Interface.FontSize != DefaultFontSize || def.Interface.Zoom != DefaultZoom {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	// Seed an unknown legacy field to ensure SaveSettings preserves it.
	if err := os.WriteFile(dl.SettingsFile(), []byte(`{"legacyFlag":true,"language":"zh-CN"}`), 0o600); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	loadedLegacy, err := LoadSettings(dl.SettingsFile())
	if err != nil || loadedLegacy.Interface.Language != "zh-CN" {
		t.Fatalf("LoadSettings legacy = (%+v, %v)", loadedLegacy, err)
	}

	// Clamp out-of-range font size / zoom and verify persistence + preservation.
	loadedLegacy.Interface.Theme = "DARK"
	loadedLegacy.Interface.FontSize = 99
	loadedLegacy.Interface.Zoom = 0.25
	if err := SaveSettings(dl.SettingsFile(), loadedLegacy); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	reloaded, err := LoadSettings(dl.SettingsFile())
	if err != nil {
		t.Fatalf("LoadSettings reloaded: %v", err)
	}
	if reloaded.Interface.Theme != "dark" || reloaded.Interface.FontSize != MaxFontSize || reloaded.Interface.Zoom != MinZoom {
		t.Fatalf("clamped settings = %+v", reloaded.Interface)
	}
	rawSettings, _ := os.ReadFile(dl.SettingsFile())
	if !strings.Contains(string(rawSettings), `"legacyFlag": true`) {
		t.Fatalf("SaveSettings dropped unknown legacy key: %s", string(rawSettings))
	}

	// Generic section IO (e.g. desktop / fusion) preserves sibling core settings and legacy keys.
	type sampleSection struct {
		Density float64 `json:"density"`
		Mode    string  `json:"mode"`
	}
	var secOut sampleSection
	if found, err := LoadSettingsSection(dl.SettingsFile(), "desktop", &secOut); err != nil || found {
		t.Fatalf("LoadSettingsSection missing = (%v, %v)", found, err)
	}
	if err := SaveSettingsSection(dl.SettingsFile(), "desktop", sampleSection{Density: 0.92, Mode: "standard"}); err != nil {
		t.Fatalf("SaveSettingsSection: %v", err)
	}
	if found, err := LoadSettingsSection(dl.SettingsFile(), "desktop", &secOut); err != nil || !found || secOut.Density != 0.92 || secOut.Mode != "standard" {
		t.Fatalf("LoadSettingsSection roundtrip = (%v, %+v, %v)", found, secOut, err)
	}
	if afterSec, err := LoadSettings(dl.SettingsFile()); err != nil || afterSec.Interface.Theme != "dark" {
		t.Fatalf("LoadSettings after section write = (%+v, %v)", afterSec, err)
	}
	if !strings.HasSuffix(filepath.ToSlash(dl.CacheWallpaperDir()), "/cache/wallpaper") {
		t.Fatalf("unexpected CacheWallpaperDir: %s", dl.CacheWallpaperDir())
	}
	if !strings.HasSuffix(filepath.ToSlash(dl.CacheAvatarDir()), "/cache/avatar") {
		t.Fatalf("unexpected CacheAvatarDir: %s", dl.CacheAvatarDir())
	}
	if !strings.HasSuffix(filepath.ToSlash(dl.CacheSkillDir()), "/cache/skill") {
		t.Fatalf("unexpected CacheSkillDir: %s", dl.CacheSkillDir())
	}
	if !strings.HasSuffix(filepath.ToSlash(dl.CacheProviderModelsFile()), "/cache/provider_models.json") {
		t.Fatalf("unexpected CacheProviderModelsFile: %s", dl.CacheProviderModelsFile())
	}

	// Workspaces & ProjectMeta roundtrip.
	wid, _ := NewWorkspaceID()
	pid, _ := NewProjectID()
	wsDoc := WorkspaceDocument{
		Workspaces: []WorkspaceEntry{{
			ID:        wid,
			Name:      "Main",
			Projects:  []ProjectID{pid},
			CreatedAt: 1700000000,
			UpdatedAt: 1700000001,
		}},
	}
	if err := SaveWorkspaces(dl.WorkspaceFile(), wsDoc); err != nil {
		t.Fatalf("SaveWorkspaces: %v", err)
	}
	gotWS, err := LoadWorkspaces(dl.WorkspaceFile())
	if err != nil || len(gotWS.Workspaces) != 1 || gotWS.Workspaces[0].ID != wid {
		t.Fatalf("LoadWorkspaces = (%+v, %v)", gotWS, err)
	}

	metaPath, err := dl.ProjectMetaFile(pid)
	if err != nil {
		t.Fatalf("ProjectMetaFile: %v", err)
	}
	meta := ProjectMeta{
		ID:        pid,
		Name:      "WittyWorkGo",
		LocalPath: `/workspace/demo`,
		MetaID:    "01JFA1234567890ABCDEFGHJKM",
		Fingerprint: ProjectFingerprint{
			GitRemote:    "git@github.com:WittyRyuji/WittyWorkGo.git",
			TopLevelDirs: []string{"core", "docs", "temp"},
		},
		UpdatedAt: 1700000002,
	}
	if err := SaveProjectMeta(metaPath, meta); err != nil {
		t.Fatalf("SaveProjectMeta: %v", err)
	}
	gotMeta, err := LoadProjectMeta(metaPath)
	if err != nil || gotMeta.ID != pid || gotMeta.MetaID != meta.MetaID {
		t.Fatalf("LoadProjectMeta = (%+v, %v)", gotMeta, err)
	}
}

// TestSettingsCorruptFailClosedAndBackup verifies A1/H2: SaveSettings & SaveSettingsSection refuse to overwrite
// corrupt settings.json and create a timestamped .bad-* backup copy instead.
// TestSettingsCorruptFailClosedAndBackup 验证 H2 回归：settings.json 损坏时写入必须 fail-closed 报错并留存 .bad 备份，绝不静默清空。
func TestSettingsCorruptFailClosedAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileSettingsName)
	corruptPayload := []byte(`{"interface":{"language":"zh-CN", BROKEN`)
	if err := os.WriteFile(path, corruptPayload, 0o600); err != nil {
		t.Fatalf("write corrupt settings: %v", err)
	}

	if err := SaveSettings(path, DefaultSettings()); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("SaveSettings on corrupt file = %v, want ErrInvalidSettings", err)
	}
	if err := SaveSettingsSection(path, "desktop", map[string]any{"ok": true}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("SaveSettingsSection on corrupt file = %v, want ErrInvalidSettings", err)
	}

	// Original corrupt bytes must remain untouched (never overwritten) and a .bad-* backup must exist.
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(corruptPayload) {
		t.Fatalf("corrupt settings.json was mutated: got %q, err=%v", string(after), err)
	}
	matches, _ := filepath.Glob(path + ".bad-*")
	if len(matches) != 1 {
		t.Fatalf("expected exactly 1 deduplicated .bad-* backup for identical corrupt payload, got %d (%v)", len(matches), matches)
	}
	// Repeating failing saves with identical corrupt bytes must NOT multiply .bad-* files (P2-7 SHA-256 dedup).
	for i := 0; i < 4; i++ {
		if err := SaveSettings(path, DefaultSettings()); !errors.Is(err, ErrInvalidSettings) {
			t.Fatalf("repeat SaveSettings #%d = %v, want ErrInvalidSettings", i, err)
		}
	}
	matchesAfter, _ := filepath.Glob(path + ".bad-*")
	if len(matchesAfter) != 1 {
		t.Fatalf("SHA-256 dedup failed: expected 1 .bad-* backup after repeated saves, got %d (%v)", len(matchesAfter), matchesAfter)
	}
	// Distinct corrupt content must produce a new backup.
	corruptPayload2 := []byte(`{"interface":{"language":"en-US", BROKEN_V2`)
	if err := os.WriteFile(path, corruptPayload2, 0o600); err != nil {
		t.Fatalf("write second corrupt settings: %v", err)
	}
	backup2 := BackupCorruptSettings(path)
	if backup2 == "" {
		t.Fatalf("BackupCorruptSettings(v2) returned empty path")
	}
	matchesV2, _ := filepath.Glob(path + ".bad-*")
	if len(matchesV2) != 2 {
		t.Fatalf("expected 2 .bad-* backups after distinct corrupt payload, got %d (%v)", len(matchesV2), matchesV2)
	}
	if corrupt, _, _ := InspectSettingsCorruption(path); !corrupt {
		t.Fatalf("InspectSettingsCorruption expected corrupt=true")
	}
}

//endregion -----------------------------------------------------------------

// TestP43EventNumbers pins the wire numbers and checks full hundred prefixes.
// TestP43EventNumbers 固定事件编号并检查完整百位前缀。
func TestP43EventNumbers(t *testing.T) {
	for kind, want := range map[WittyKind]uint16{
		KindHarnessStep:                4001,
		KindHarnessSteered:             4002,
		KindHarnessStopped:             4003,
		KindHarnessRetry:               4004,
		KindHarnessRetryResumed:        4005,
		KindHarnessRetryExhausted:      4006,
		KindHarnessFinalizing:          4007,
		KindHarnessCallValidated:       4101,
		KindHarnessResourceWaiting:     4102,
		KindHarnessResourceReady:       4103,
		KindHarnessDispatched:          4104,
		KindHarnessNotDispatched:       4105,
		KindHarnessResultPaired:        4106,
		KindHarnessQuestion:            4201,
		KindHarnessAnswered:            4202,
		KindHarnessQuestionCancelled:   4203,
		KindHarnessPermissionRequested: 4204,
		KindHarnessPermissionGranted:   4205,
		KindHarnessPermissionDenied:    4206,
		KindHarnessCompactRequested:    4207,
		KindHarnessCompactGranted:      4208,
		KindHarnessCompactDenied:       4209,
		KindLibraryFree:                5001,
		KindLibraryAcquired:            5002,
		KindLibraryReleased:            5003,
		KindLibraryExclusiveAcquired:   5004,
		KindLibraryScopeReduced:        5005,
		KindLibraryExclusiveReleased:   5006,
		KindLibraryRequested:           5101,
		KindLibraryQueued:              5102,
		KindLibraryAwakened:            5103,
		KindLibraryGranted:             5104,
		KindLibraryReturned:            5105,
		KindLibraryDenied:              5106,
		KindLibraryCancelled:           5107,
		KindLibraryTimedOut:            5108,
		KindLibraryRevoked:             5109,
		KindLibraryVersionValidated:    5201,
		KindLibraryVersionInvalidated:  5202,
		KindLibraryCreated:             5203,
		KindLibraryModified:            5204,
		KindLibraryDeleted:             5205,
		KindLibraryMoved:               5206,
		KindLibraryModeChanged:         5207,
		KindLibraryChangeRecorded:      5208,
		KindLibraryVersionConflict:     5301,
		KindLibraryScopeConflict:       5302,
		KindLibraryDeadlock:            5303,
		KindLibraryPendingReview:       5304,
		KindLibraryReconciled:          5305,
		KindLibraryInterrupted:         5306,
		KindLibraryRecovering:          5307,
		KindLibraryRecovered:           5308,
		KindLibraryRecoveryFailed:      5309,
		64012:                          64012, 64999: 64999, KindCapsuleCompactProgress: 3007,
	} {
		if uint16(kind) != want || WittyKindToGroup(kind) != want/100 || WittyKindToDomain(kind) != WittyDomain(want/1000) || WittyKindValidate(kind) != nil {
			t.Fatalf("invalid kind %d (%d)", kind, want)
		}
	}
	for i, d := range []WittyDomain{DomainLibrary, DomainTool, DomainMemory, DomainFusion, DomainCloud} {
		if int(d) != i+5 || strings.HasPrefix(d.String(), "domain_") {
			t.Fatal(d)
		}
	}
}

// TestP44DomainEdges checks unsigned decoding before narrowing a wire number.
// TestP44DomainEdges 验证事件解码先检查范围再缩窄类型。
func TestP44DomainEdges(t *testing.T) {
	for _, v := range []int{32767, 32768, 32999, 33000, 33999, 64000, 64999, 65000, 65535, 65536} {
		k, err := WittyKindParse(v)
		if (err == nil) != (v < 65000) || err == nil && (int(k) != v || int(WittyKindToGroup(k)) != v/100) {
			t.Fatal(v, k, err)
		}
	}
}
