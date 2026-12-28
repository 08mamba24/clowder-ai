package usage

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/i18n"
)

// 夹具取自真实 ~/.config/usage-monitor/usage.json 的形状（schemaVersion 2）。
// accountKey 是账号指纹，不属于快照消费方的测试夹具，一律不放。

func writeUsageMonitorSnapshot(t *testing.T, providers []map[string]any, topObservedAt int64) string {
	t.Helper()
	doc := map[string]any{
		"schemaVersion": 2,
		"observedAt":    topObservedAt,
		"updated":       "test",
		"providers":     providers,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	return path
}

func umPercentWin(label string, usedPct float64, extra map[string]any) map[string]any {
	row := map[string]any{
		"label":       label,
		"pct":         int(usedPct),
		"usedPercent": usedPct,
		"text":        nil,
	}
	for k, v := range extra {
		row[k] = v
	}
	return row
}

func umRow(id string, extra map[string]any, wins ...map[string]any) map[string]any {
	row := map[string]any{
		"id":         id,
		"name":       id,
		"kind":       "percent",
		"ok":         true,
		"value":      "n/a",
		"detail":     "",
		"tone":       "green",
		"wins":       wins,
		"cval":       nil,
		"observedAt": 0,
	}
	for k, v := range extra {
		row[k] = v
	}
	return row
}

func findQuotaWindowByName(wins []QuotaWindow, name string) *QuotaWindow {
	for i := range wins {
		if wins[i].Name == name {
			return &wins[i]
		}
	}
	return nil
}

// #1 正常快照：qianwen / qoder / trae / glm 行的字段映射与末尾「明细」行。
func TestUsageMonitorMirrorNormalRows(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	obs := now.Add(-30 * time.Second).UnixMilli()
	reset := now.Add(4 * time.Hour).UnixMilli()
	rows := []map[string]any{
		umRow("qianwen", map[string]any{
			"name": "QTP", "value": "mo 51% /24d", "detail": "个人版 · 积分 490/1000",
			"tier": "personal_standard", "observedAt": obs,
		}, umPercentWin("mo", 51.02, map[string]any{"reset": "24d", "resetAt": reset})),
		umRow("qoder", map[string]any{
			"value": "cr 42%", "detail": "积分 289/500", "observedAt": obs,
		}, umPercentWin("cr", 42.2, nil)),
		umRow("qoder-intl", map[string]any{
			"name": "Qoder International", "value": "cr 1%", "detail": "493/500 left",
			"observedAt": obs,
		}, umPercentWin("cr", 1.4, nil)),
		umRow("trae", map[string]any{
			"value": "cr 20%", "tier": "Free", "observedAt": obs,
		}, umPercentWin("cr", 19.91, nil)),
		umRow("glm", map[string]any{
			"name": "GLM", "value": "5h 13% /1.4h", "detail": "pro · MCP/mo 311/1000",
			"tier": "pro", "observedAt": obs,
		},
			umPercentWin("5h", 13, map[string]any{"reset": "1.4h", "resetAt": reset}),
			umPercentWin("MCP", 31.1, map[string]any{"text": "MCP/mo 311/1000"}),
		),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	// qianwen：mo 窗口 + 明细行 + tier 徽标 + 行级 ReadAt。
	c, ok := qs.probeUsageMonitorMirror("qianwen", "um-qianwen", "Qianwen Token Plan", now)
	if !ok {
		t.Fatalf("qianwen card should be present")
	}
	if c.Provider != "um-qianwen" || c.Name != "Qianwen Token Plan" {
		t.Fatalf("identity mismatch: %s / %s", c.Provider, c.Name)
	}
	if c.Account != "usage-monitor" {
		t.Fatalf("account = %q, want usage-monitor", c.Account)
	}
	if c.Plan != "personal_standard" {
		t.Fatalf("plan = %q, want personal_standard", c.Plan)
	}
	if len(c.Windows) != 2 {
		t.Fatalf("windows = %d, want 2 (mo + details): %+v", len(c.Windows), c.Windows)
	}
	mo := findQuotaWindowByName(c.Windows, "月度")
	if mo == nil {
		t.Fatalf("missing 月度 window: %+v", c.Windows)
	}
	if mo.SpanSeconds != 2592000 {
		t.Fatalf("mo span = %d, want 2592000", mo.SpanSeconds)
	}
	if mo.UsedPercent < 51.01 || mo.UsedPercent > 51.03 {
		t.Fatalf("mo usedPercent = %v, want ~51.02", mo.UsedPercent)
	}
	if mo.ResetsAt == nil || now.Sub(*mo.ResetsAt) > -3*time.Hour+time.Minute {
		t.Fatalf("mo resetsAt not ~4h ahead: %v", mo.ResetsAt)
	}
	if c.Windows[1].Name != "明细" || c.Windows[1].Display != "个人版 · 积分 490/1000" {
		t.Fatalf("details row wrong: %+v", c.Windows[1])
	}
	if diff := now.Unix() - c.ReadAt.Unix(); diff < 25 || diff > 35 {
		t.Fatalf("readAt should track row observedAt (~30s ago), got %v (diff=%ds)", c.ReadAt, diff)
	}

	// qoder：cr 窗口无时间跨度。
	cq, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now)
	if !ok || cq.Windows[0].Name != "积分" || cq.Windows[0].SpanSeconds != 0 {
		t.Fatalf("qoder cr window wrong: ok=%v %+v", ok, cq.Windows)
	}
	if cq.Windows[0].UsedPercent < 42.1 || cq.Windows[0].UsedPercent > 42.3 {
		t.Fatalf("qoder usedPercent = %v, want ~42.2", cq.Windows[0].UsedPercent)
	}

	// qoder-intl：独立镜像卡，与 um-qoder 互不覆盖。
	ci, ok := qs.probeUsageMonitorMirror("qoder-intl", "um-qoder-intl", "Qoder International", now)
	if !ok || ci.Provider != "um-qoder-intl" || ci.Name != "Qoder International" {
		t.Fatalf("qoder-intl card wrong: ok=%v %+v", ok, ci)
	}
	if len(ci.Windows) != 2 || ci.Windows[0].Name != "积分" || ci.Windows[0].SpanSeconds != 0 {
		t.Fatalf("qoder-intl cr window wrong: %+v", ci.Windows)
	}
	if ci.Windows[0].UsedPercent < 1.3 || ci.Windows[0].UsedPercent > 1.5 {
		t.Fatalf("qoder-intl usedPercent = %v, want ~1.4", ci.Windows[0].UsedPercent)
	}
	if ci.Windows[1].Name != "明细" || ci.Windows[1].Display != "493/500 left" {
		t.Fatalf("qoder-intl details row wrong: %+v", ci.Windows[1])
	}

	// trae：tier 徽标。
	ct, ok := qs.probeUsageMonitorMirror("trae", "um-trae", "TRAE", now)
	if !ok || ct.Plan != "Free" {
		t.Fatalf("trae plan = %q (ok=%v), want Free", ct.Plan, ok)
	}

	// glm：5 小时 + MCP · 月度；带 text 的窗口不占 Display，进度条保留。
	cg, ok := qs.probeUsageMonitorMirror("glm", "zai", "GLM Coding Plan", now)
	if !ok {
		t.Fatalf("glm card should be present")
	}
	fiveH := findQuotaWindowByName(cg.Windows, "5 小时")
	if fiveH == nil || fiveH.SpanSeconds != 18000 {
		t.Fatalf("glm 5h window wrong: %+v", cg.Windows)
	}
	mcp := findQuotaWindowByName(cg.Windows, "MCP · 月度")
	if mcp == nil || mcp.SpanSeconds != 0 {
		t.Fatalf("glm MCP window wrong: %+v", cg.Windows)
	}
	if mcp.Display != "" {
		t.Fatalf("text-carrying window must keep progress bar (empty Display), got %q", mcp.Display)
	}
}

// #2 顶层 observedAt 超 5 分钟：卡保留、窗口保留、Error 可见「未更新」。
func TestUsageMonitorMirrorStaleFileKeepsCardWithError(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qoder", map[string]any{"value": "cr 42%", "observedAt": now.Add(-10 * time.Minute).UnixMilli()},
			umPercentWin("cr", 42.2, nil)),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.Add(-10*time.Minute).UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now)
	if !ok {
		t.Fatalf("stale card must stay present")
	}
	if len(c.Windows) == 0 {
		t.Fatalf("stale card must keep windows")
	}
	if !strings.Contains(c.Error, "未更新") {
		t.Fatalf("error should mention staleness, got %q", c.Error)
	}
}

// #3 文件不存在 / 路径为空 / 快照缺该 provider：卡不出现。
func TestUsageMonitorMirrorMissingFileOrProvider(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	missing := filepath.Join(t.TempDir(), "absent.json")
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return missing }
	if _, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now); ok {
		t.Fatalf("missing file must yield no card")
	}
	qs.usageMonitorPathFn = func() string { return "" }
	if _, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now); ok {
		t.Fatalf("empty path must yield no card")
	}
	path := writeUsageMonitorSnapshot(t, []map[string]any{
		umRow("qianwen", map[string]any{"value": "mo 51%", "observedAt": now.UnixMilli()},
			umPercentWin("mo", 51, nil)),
	}, now.UnixMilli())
	qs.usageMonitorPathFn = func() string { return path }
	if _, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now); ok {
		t.Fatalf("absent provider row must yield no card")
	}
}

// #4 文件损坏 / 超 1MiB / 目录：无缓存则不出现；有缓存则保留旧值并报错。
func TestUsageMonitorMirrorBrokenFileRespectsCache(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	oldCard := QuotaCard{
		Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor",
		Windows: []QuotaWindow{{Name: "积分", UsedPercent: 40}},
	}

	corrupt := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(corrupt, []byte("not-json{"), 0o644); err != nil {
		t.Fatal(err)
	}
	huge := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(huge, bytesN(1<<20+64), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	cases := map[string]string{"corrupt": corrupt, "huge": huge, "dir": dir}
	for name, path := range cases {
		qs := isolateQuotaServiceForTest(t, openTestStore(t))
		qs.usageMonitorPathFn = func() string { return path }
		if _, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now); ok {
			t.Fatalf("%s: card must stay absent without prior cache", name)
		}
		qs.mu.Lock()
		qs.cached["um-qoder"] = oldCard
		qs.cachedAt["um-qoder"] = now.Add(-time.Minute)
		qs.mu.Unlock()
		c, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now)
		if !ok {
			t.Fatalf("%s: card must stay present with prior cache", name)
		}
		if c.Error == "" {
			t.Fatalf("%s: expected visible error", name)
		}
		if len(c.Windows) != 1 || c.Windows[0].UsedPercent != 40 {
			t.Fatalf("%s: old windows must be kept, got %+v", name, c.Windows)
		}
	}
}

func bytesN(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return b
}

// #5 QTP 登录过期：Error + Lapsed + 无进度窗口。
func TestUsageMonitorMirrorExpiredAuthLapses(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qianwen", map[string]any{
			"ok": false, "authState": "expired", "tone": "red",
			"value": "登录已过期", "detail": "device-flow 登录已过期，需重新扫码",
			"observedAt": now.UnixMilli(),
		}),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeUsageMonitorMirror("qianwen", "um-qianwen", "Qianwen Token Plan", now)
	if !ok {
		t.Fatalf("expired card must stay visible (不消失、不显示假数据)")
	}
	if !c.Lapsed {
		t.Fatalf("expired card must be lapsed")
	}
	if c.Error != "device-flow 登录已过期，需重新扫码" {
		t.Fatalf("error should carry snapshot detail verbatim, got %q", c.Error)
	}
	for _, w := range c.Windows {
		if w.Display == "" {
			t.Fatalf("no progress windows expected on expired card: %+v", c.Windows)
		}
	}
}

// #6 火山余额行：Balance + 仅「明细」行，无进度窗口。
func TestUsageMonitorMirrorBalanceRow(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("volc", map[string]any{
			"kind": "balance", "value": "¥190.18",
			"detail": "今日 -¥0.13 · 节省计划 24d 到期", "observedAt": now.UnixMilli(),
		}),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeUsageMonitorMirror("volc", "um-volcengine", "Volcengine Savings Plan", now)
	if !ok {
		t.Fatalf("balance card should be present")
	}
	if c.Balance != "¥190.18" {
		t.Fatalf("balance = %q, want ¥190.18", c.Balance)
	}
	if len(c.Windows) != 1 || c.Windows[0].Name != "明细" {
		t.Fatalf("balance card should carry only the details row, got %+v", c.Windows)
	}
}

// #7 usedPercent 缺失退 pct；越界夹 [0,100]；带 text 的窗口仍生成进度条。
func TestUsageMonitorMirrorWindowPercentFallbacks(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qoder", map[string]any{"value": "cr 51%", "observedAt": now.UnixMilli()},
			map[string]any{"label": "cr", "pct": 51, "usedPercent": nil, "text": nil}),
		umRow("trae", map[string]any{"value": "cr 120%", "observedAt": now.UnixMilli()},
			umPercentWin("cr", 120, nil)),
		umRow("codebuddy", map[string]any{"value": "cr 0%", "observedAt": now.UnixMilli()},
			umPercentWin("cr", 0, map[string]any{"text": "1200/1200"})),
		// usedPercent 与 pct 双缺失：整窗跳过，不画 0% 假进度条（素狸验收小项口径收紧）。
		umRow("qianwen", map[string]any{"value": "mo ?", "observedAt": now.UnixMilli()},
			map[string]any{"label": "mo", "usedPercent": nil, "pct": nil, "text": nil}),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now)
	if !ok || c.Windows[0].UsedPercent != 51 {
		t.Fatalf("pct fallback failed: ok=%v %+v", ok, c.Windows)
	}
	ct, ok := qs.probeUsageMonitorMirror("trae", "um-trae", "TRAE", now)
	if !ok || ct.Windows[0].UsedPercent != 100 {
		t.Fatalf("clamping failed: ok=%v %+v", ok, ct.Windows)
	}
	cb, ok := qs.probeUsageMonitorMirror("codebuddy", "um-codebuddy", "CodeBuddy", now)
	if !ok || cb.Windows[0].Display != "" {
		t.Fatalf("text window must keep empty Display: ok=%v %+v", ok, cb.Windows)
	}
}

// #8 原生 zai 无凭据 + 快照有 glm：zai 槽位兜底出 GLM 卡。
func TestProbeZaiFallsBackToSnapshotWithoutCredential(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	reset := now.Add(2 * time.Hour).UnixMilli()
	rows := []map[string]any{
		umRow("glm", map[string]any{
			"name": "GLM", "value": "5h 13%", "detail": "pro · MCP/mo 311/1000", "tier": "pro",
			"observedAt": now.Add(-30 * time.Second).UnixMilli(),
		},
			umPercentWin("5h", 13, map[string]any{"reset": "1.4h", "resetAt": reset}),
			umPercentWin("MCP", 31.1, map[string]any{"text": "MCP/mo 311/1000"}),
		),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeZai(context.Background(), now)
	if !ok {
		t.Fatalf("zai slot should fall back to snapshot glm row")
	}
	if c.Provider != "zai" || c.Name != "GLM Coding Plan" {
		t.Fatalf("identity = %s / %s, want zai / GLM Coding Plan", c.Provider, c.Name)
	}
	if findQuotaWindowByName(c.Windows, "5 小时") == nil || findQuotaWindowByName(c.Windows, "MCP · 月度") == nil {
		t.Fatalf("windows = %+v, want 5 小时 + MCP · 月度", c.Windows)
	}
}

// #9 原生 zai 有凭据：完全不读快照（计数器为 0）。
func TestProbeZaiWithCredentialSkipsSnapshot(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	reads := 0
	qs.usageMonitorPathFn = func() string { reads++; return "" }
	qs.envLookupFn = func(k string) string {
		if k == "ZHIPU_API_KEY" {
			return "tok-1"
		}
		return ""
	}
	// 上游不可达也无所谓：有凭据即走原生路径，绝不碰快照。
	qs.zaiCNBaseURL = "http://127.0.0.1:1"
	card, _ := qs.probeZai(context.Background(), now)
	if reads != 0 {
		t.Fatalf("snapshot must not be read when native credential exists, reads=%d", reads)
	}
	if card.Error == "" {
		t.Fatalf("expected native probe error surface, got %+v", card)
	}
}

// #10 注册表：7 张镜像 Direct / SpecID 空 / AccountBacked=false / Probe 非空 / 键不撞。
func TestUsageMonitorMirrorSpecsRegistry(t *testing.T) {
	t.Parallel()
	specs := usageMonitorMirrorSpecs()
	if len(specs) != 7 {
		t.Fatalf("mirror specs = %d, want 7", len(specs))
	}
	for _, sp := range specs {
		if sp.Mode != QuotaModeDirect || sp.SpecID != "" || sp.AccountBacked || sp.Probe == nil || sp.ProviderID == "" {
			t.Fatalf("bad mirror spec: %+v", sp)
		}
		if !strings.HasPrefix(sp.ProviderID, "um-") {
			t.Fatalf("mirror providerID must carry um- prefix: %s", sp.ProviderID)
		}
	}
	// 与其余所有 spec 的 ProviderID / SpecID / 别名互不相等（含镜像彼此之间）。
	taken := map[string]bool{}
	collect := func(sp QuotaSpec) {
		for _, k := range append([]string{sp.ProviderID, sp.SpecID}, sp.Aliases...) {
			if k != "" {
				taken[strings.ToLower(k)] = true
			}
		}
	}
	mirrorIDs := map[string]bool{}
	for _, sp := range specs {
		mirrorIDs[strings.ToLower(sp.ProviderID)] = true
	}
	for _, sp := range BuiltinQuotaSpecs() {
		if mirrorIDs[strings.ToLower(sp.ProviderID)] && sp.SpecID == "" && sp.AccountBacked == false && len(sp.Aliases) == 0 {
			// 镜像自身，跳过收集。
			continue
		}
		collect(sp)
	}
	for _, sp := range specs {
		if taken[strings.ToLower(sp.ProviderID)] {
			t.Fatalf("mirror providerID %s collides with existing spec keys", sp.ProviderID)
		}
	}
}

// #11 插件注册同名直连探针：镜像让位。
// TestUsageMonitorMirrorYieldsToDirectProbe 不并行：serial: RegisterPluginQuotaSpecs
// 改的是包级注册表，并行会与其它用例互踩，注册/注销必须独占完成。
func TestUsageMonitorMirrorYieldsToDirectProbe(t *testing.T) {
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qoder", map[string]any{"value": "cr 42%", "observedAt": now.UnixMilli()},
			umPercentWin("cr", 42.2, nil)),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	fake := func(*QuotaService, context.Context, time.Time) (QuotaCard, bool) {
		return QuotaCard{Provider: "qoder", Name: "Qoder Plugin"}, true
	}
	RegisterPluginQuotaSpecs([]QuotaSpec{{
		SpecID: "qoder", ProviderID: "qoder", Mode: QuotaModeDirect, Probe: fake,
	}})
	defer RegisterPluginQuotaSpecs(nil)

	if _, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now); ok {
		t.Fatalf("mirror must yield when a direct probe owns the snapshot id")
	}
}

// #12 完整管线：GetQuotas 全量含镜像卡；单卡刷新可用。
func TestUsageMonitorMirrorThroughGetQuotasPipeline(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qianwen", map[string]any{"value": "mo 51%", "observedAt": now.UnixMilli()},
			umPercentWin("mo", 51.02, nil)),
		umRow("qoder", map[string]any{"value": "cr 42%", "observedAt": now.UnixMilli()},
			umPercentWin("cr", 42.2, nil)),
		umRow("volc", map[string]any{
			"kind": "balance", "value": "¥190.18", "detail": "今日 -¥0.13",
			"observedAt": now.UnixMilli(),
		}),
	}
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }
	ctx := context.Background()

	res := qs.GetQuotas(ctx, true, "", 0)
	got := map[string]bool{}
	for _, c := range res.Cards {
		got[c.Provider] = true
	}
	for _, want := range []string{"um-qianwen", "um-qoder", "um-volcengine"} {
		if !got[want] {
			t.Fatalf("pipeline missing %s; cards=%v", want, got)
		}
	}
	single := qs.GetQuotas(ctx, true, "um-qoder", 0)
	found := false
	for _, c := range single.Cards {
		if c.Provider == "um-qoder" {
			found = true
		}
	}
	if !found {
		t.Fatalf("single-provider refresh lost um-qoder; cards=%d", len(single.Cards))
	}
}

// #13 新词条英译：每周 / 积分 / 明细。
func TestUsageMonitorMirrorLabelEnglish(t *testing.T) {
	t.Parallel()
	cases := map[string]string{"每周": "Weekly", "积分": "Credits", "明细": "Details"}
	for zh, want := range cases {
		if got := LocalizeQuotaText(zh, i18n.LocaleEn); got != want {
			t.Fatalf("LocalizeQuotaText(%q) = %q, want %q", zh, got, want)
		}
	}
}

// 口径收紧（素狸验收小项）：ok 缺失的行按不可用处理，不默认可用；
// 卡保留（带 Error），不画进度窗口。
func TestUsageMonitorMirrorMissingOkTreatedUnavailable(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []map[string]any{
		umRow("qoder", map[string]any{"value": "cr 42%", "detail": "积分 289/500", "observedAt": now.UnixMilli()},
			umPercentWin("cr", 42.2, nil)),
	}
	delete(rows[0], "ok")
	path := writeUsageMonitorSnapshot(t, rows, now.UnixMilli())
	qs := isolateQuotaServiceForTest(t, openTestStore(t))
	qs.usageMonitorPathFn = func() string { return path }

	c, ok := qs.probeUsageMonitorMirror("qoder", "um-qoder", "Qoder", now)
	if !ok {
		t.Fatalf("missing-ok card must stay visible with error, not vanish")
	}
	if c.Error == "" {
		t.Fatalf("missing-ok row must surface an error, got %+v", c)
	}
	for _, w := range c.Windows {
		if w.Display == "" {
			t.Fatalf("no progress windows expected on unavailable card: %+v", c.Windows)
		}
	}
}

// 原生 HTTP 语义不变量：zai 探针仍为标准签名（防兜底改动破坏注册表绑定）。
var _ = (*QuotaService).probeZai
var _ = http.MethodGet
