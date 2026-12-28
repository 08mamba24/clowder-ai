package usage

// usage-monitor 只读快照镜像（F003）。
//
// usage-monitor 是本机唯一的用量采集器，每 60s 原子覆写 ~/.config/usage-monitor/usage.json
// （schema v2，README 明确该文件是给只读消费方用的）。这里在既有额度刷新周期里读它，
// 把未接入原生探针的池子（千问 Token Plan、Qoder、CodeBuddy、TRAE、火山节省计划、自定义）
// 镜像成额度卡；GLM 在原生 zai 探针拿不到凭据时从同一快照兜底（见 quotas_extra.go probeZai）。
//
// 铁律：只读文件，绝不启动 providers.py，也不向任何上游发请求。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// usage-monitor 每 60s 一轮；顶层 observedAt 超过 5 分钟视为采集器已停。
	// 5 分钟 = 采集周期的 5 倍，也与猫咖自身额度 TTL（defaultQuotaTTL）对齐。
	usageMonitorMaxAge = 5 * time.Minute
	// 只读 ≤1MiB 的普通文件；坏路径（损坏、超限、设备文件）不能拖住整条额度刷新。
	usageMonitorMaxSize = 1 << 20
)

func defaultUsageMonitorSnapshotPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "usage-monitor", "usage.json")
}

// 快照 JSON（schemaVersion 2）。指针字段区分「缺失」与「0」。
type usageMonitorSnapshot struct {
	SchemaVersion *int                      `json:"schemaVersion"`
	ObservedAt    *int64                    `json:"observedAt"`
	Providers     []usageMonitorProviderRow `json:"providers"`
}

type usageMonitorProviderRow struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	Kind       string                  `json:"kind"`
	OK         *bool                   `json:"ok"`
	Pct        *float64                `json:"pct"`
	Value      string                  `json:"value"`
	Detail     string                  `json:"detail"`
	Tier       *string                 `json:"tier"`
	AuthState  string                  `json:"authState"`
	ObservedAt *int64                  `json:"observedAt"`
	Wins       []usageMonitorWindowRow `json:"wins"`
}

type usageMonitorWindowRow struct {
	Label       string   `json:"label"`
	Pct         *float64 `json:"pct"`
	UsedPercent *float64 `json:"usedPercent"`
	ResetAt     *int64   `json:"resetAt"`
	Text        *string  `json:"text"`
}

type usageMonitorMirror struct{ SnapshotID, ProviderID, Name string }

// 一家一卡、显式白名单；与原生重叠的（codex / grok / deepseek / gemini / agy-3p / minimax /
// claude / spark）不进表，结构上不会出现重复卡。custom 的卡名取快照 name。
var usageMonitorMirrors = []usageMonitorMirror{
	{"qianwen", "um-qianwen", "Qianwen Token Plan"},
	{"qoder", "um-qoder", "Qoder"},
	{"qoder-intl", "um-qoder-intl", "Qoder International"},
	{"codebuddy", "um-codebuddy", "CodeBuddy"},
	{"trae", "um-trae", "TRAE"},
	{"volc", "um-volcengine", "Volcengine Savings Plan"},
	{"custom", "um-custom", ""},
}

// usageMonitorWindowShape maps a snapshot window label to the display name and
// span used by native cards (naming aligned with zai / kimi). Credits-like pools
// carry no time span and stay out of pace calculations.
func usageMonitorWindowShape(label string) (string, int64) {
	switch label {
	case "5h":
		return "5 小时", 18000
	case "7d":
		return "7 天", 604800
	case "wk":
		return "每周", 604800
	case "mo":
		return "月度", 2592000
	case "MCP":
		return "MCP · 月度", 0
	case "cr":
		return "积分", 0
	default:
		return label, 0
	}
}

// usageMonitorMirrorSpecs returns the read-only snapshot probe cards sourced
// from usage-monitor. SpecID stays empty (standalone plan precedent: zai /
// opencode-go) and AccountBacked stays false: mirrors are not account-switchable
// CLI harnesses, so they must never appear in runtime parity sweeps.
func usageMonitorMirrorSpecs() []QuotaSpec {
	out := make([]QuotaSpec, 0, len(usageMonitorMirrors))
	for _, m := range usageMonitorMirrors {
		m := m
		out = append(out, QuotaSpec{
			ProviderID: m.ProviderID,
			Mode:       QuotaModeDirect,
			Probe: func(qs *QuotaService, ctx context.Context, now time.Time) (QuotaCard, bool) {
				return qs.probeUsageMonitorMirror(m.SnapshotID, m.ProviderID, m.Name, now)
			},
		})
	}
	return out
}

// readUsageMonitorSnapshot reads the cache file with size and type guards.
// 本地小文件读取无需外层 ctx：fetchOne 在 Probe 前后已各做一次取消检查。
func readUsageMonitorSnapshot(path string) (*usageMonitorSnapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if fi.Size() > usageMonitorMaxSize {
		return nil, fmt.Errorf("snapshot exceeds %d bytes", usageMonitorMaxSize)
	}
	raw, err := io.ReadAll(io.LimitReader(f, usageMonitorMaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > usageMonitorMaxSize {
		return nil, fmt.Errorf("snapshot exceeds %d bytes", usageMonitorMaxSize)
	}
	var snap usageMonitorSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// probeUsageMonitorMirror is the mirror-spec entry: it applies the yield
// check (D7) before building the card. Keep every registry lookup OUT of
// usageMonitorCard below — probeZai (reachable from the builtinQuotaSpecs
// var initializer) calls the core directly, so a registry call here would
// recreate the var-init dependency cycle.
// present=false means "this card should not appear".
func (qs *QuotaService) probeUsageMonitorMirror(snapshotID, providerID, name string, now time.Time) (QuotaCard, bool) {
	// 让位检查（D7）：快照 id 若被非镜像的直连探针认领（例如日后装了自带 fetch_usage
	// 的 Qoder 插件），镜像自动退场。GLM 兜底不走本函数：它消费的是 zai 槽位本身，
	// 且绕开本检查后 probeZai 的静态调用链不再触及 registry，包级 var 初始化无环。
	if sp, ok := findDirectQuotaSpec(snapshotID); ok &&
		!strings.HasPrefix(strings.ToLower(sp.ProviderID), "um-") &&
		sp.ProviderID != providerID {
		return QuotaCard{}, false
	}
	return qs.usageMonitorCard(snapshotID, providerID, name, now)
}

// usageMonitorCard builds one card from a snapshot row (no yield check).
func (qs *QuotaService) usageMonitorCard(snapshotID, providerID, name string, now time.Time) (QuotaCard, bool) {
	path := ""
	if qs.usageMonitorPathFn != nil {
		path = strings.TrimSpace(qs.usageMonitorPathFn())
	}
	if path == "" {
		return QuotaCard{}, false
	}

	snap, readErr := readUsageMonitorSnapshot(path)
	if readErr != nil {
		// 文件级失败（D5）：仅当此前出过这张卡才报错并保留旧值；从没出过则保持不出现。
		qs.mu.Lock()
		prev, had := qs.cached[providerID]
		qs.mu.Unlock()
		if !had {
			return QuotaCard{}, false
		}
		card := prev
		// 直接覆盖而非拼接：坏文件状态会持续到下一轮成功读取，
		// 拼接会让缓存里的文案每轮刷新变长一次（素狸验收意见必修项）。
		card.Error = fmt.Sprintf("无法读取 usage-monitor 快照: %v", readErr)
		return card, true
	}

	var row *usageMonitorProviderRow
	for i := range snap.Providers {
		if snap.Providers[i].ID == snapshotID {
			row = &snap.Providers[i]
			break
		}
	}
	if row == nil {
		// 快照没有该 provider：该卡消失（与 usage-monitor「缺凭据即隐藏」同口径）。
		return QuotaCard{}, false
	}

	cardName := name
	if cardName == "" {
		cardName = strings.TrimSpace(row.Name)
	}
	if cardName == "" {
		cardName = snapshotID
	}

	card := QuotaCard{
		Provider: providerID,
		Name:     cardName,
		Account:  "usage-monitor",
		Windows:  []QuotaWindow{},
	}
	if tier := strings.TrimSpace(pointerValue(row.Tier)); tier != "" {
		card.Plan = tier
	}

	// 口径收紧（素狸验收小项）：ok 缺失说明快照行不完整，按不可用处理而非默认可用。
	rowOK := row.OK != nil && *row.OK
	if !rowOK {
		// ok=false（D5/D6）：Error = 快照 detail 原文，无进度窗口、不追加「明细」行
		// （同一句话不重复出现在卡上）；不消失、不显示假数据。
		card.Error = firstNonEmpty(strings.TrimSpace(row.Detail), strings.TrimSpace(row.Value), "快照标记该池不可用")
		if row.AuthState == "expired" {
			card.Lapsed = true
		}
	} else {
		if row.Kind == "balance" && strings.TrimSpace(row.Value) != "" {
			card.Balance = strings.TrimSpace(row.Value)
		}
		for _, w := range row.Wins {
			var used float64
			haveUsed := false
			switch {
			case w.UsedPercent != nil:
				used, haveUsed = *w.UsedPercent, true
			case w.Pct != nil:
				used, haveUsed = *w.Pct, true
			}
			if !haveUsed {
				// usedPercent 与 pct 双缺失：不画 0% 假进度条，直接跳过该窗口。
				continue
			}
			used = math.Max(0, math.Min(100, used))
			win := QuotaWindow{}
			win.Name, win.SpanSeconds = usageMonitorWindowShape(w.Label)
			win.UsedPercent = used
			if w.ResetAt != nil && *w.ResetAt > now.UnixMilli() {
				t := time.UnixMilli(*w.ResetAt).UTC()
				win.ResetsAt = &t
			}
			// 带 text 的窗口不用 Display（否则进度条会消失）；文本汇总进末尾「明细」行。
			card.Windows = append(card.Windows, win)
		}
	}
	if detail := strings.TrimSpace(row.Detail); detail != "" && rowOK {
		card.Windows = append(card.Windows, QuotaWindow{Name: "明细", Display: detail})
	}

	if row.ObservedAt != nil && *row.ObservedAt > 0 {
		t := time.UnixMilli(*row.ObservedAt).UTC()
		card.ReadAt = &t
	}

	if snap.ObservedAt != nil && *snap.ObservedAt > 0 {
		if age := now.Sub(time.UnixMilli(*snap.ObservedAt)); age > usageMonitorMaxAge {
			note := fmt.Sprintf("usage-monitor 已 %d 分钟未更新", int(age.Minutes()))
			if card.Error != "" {
				card.Error += " · " + note
			} else {
				card.Error = note
			}
		}
	}
	return card, true
}

func pointerValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
