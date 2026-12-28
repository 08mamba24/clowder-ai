import { Coins } from "lucide-react";
import type { UsageQuotaCard, UsageQuotaWindow } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { quotaTone } from "../../lib/quotaDisplay";
import { computeQuotaPace, quotaNotStarted } from "../../lib/quotaPace";
import { QuotaBar } from "../../ui/QuotaBar";
import { RefreshSpinner } from "../../ui/WorkingIndicator";
import { QuotaProviderIcon } from "./QuotaCardView";
import type { MergedQuotaRow } from "./quotaGroup";
import { fmtResetCountdown, maskAccount, type UsagePageProps } from "./usageFormat";

function mergedRowLabel(
  row: MergedQuotaRow,
  L: (zh: string, en: string) => string,
): string {
  switch (row.source.labelKey) {
    case "qoder_cn":
      return L("Qoder CN", "Qoder CN");
    case "qoder_intl":
      return L("Qoder 国际版", "Qoder International");
    case "qianwen_qtp":
      return L("千问 QTP", "Qianwen QTP");
    case "codebuddy":
      return L("CodeBuddy", "CodeBuddy");
    case "trae":
      return L("TRAE", "TRAE");
    case "deepseek_balance":
      return L("DeepSeek 余额", "DeepSeek Balance");
    case "volcengine":
      return L("火山引擎节省计划", "Volcengine Savings Plan");
    default:
      return row.card.name || row.card.provider;
  }
}

export interface MergedQuotaCardProps {
  onOpenAccountSettings?: UsagePageProps["onOpenAccountSettings"];
  rows: MergedQuotaRow[];
  nowMs: number;
  showRemaining: boolean;
  maskAccountName: boolean;
  refreshing: boolean;
  onRefreshAll: () => void;
}

function accountDisplayOf(card: UsageQuotaCard, maskAccountName: boolean): string {
  const acct = card.account ? (maskAccountName ? maskAccount(card.account) : card.account) : "";
  const alias = card.alias ? (maskAccountName ? maskAccount(card.alias) : card.alias) : "";
  if (alias && acct && alias !== acct) return `${alias} · ${acct}`;
  return alias || acct;
}

function pctText(w: UsageQuotaWindow, showRemaining: boolean, L: (zh: string, en: string) => string): string {
  const used = Math.min(100, Math.max(0, w.usedPercent || 0));
  const rem = Math.max(0, Math.round((100 - used) * 10) / 10);
  if (w.display) return w.display;
  return (showRemaining ? L("剩余 ", "Remaining ") : L("已用 ", "Used ")) + `${showRemaining ? rem : Math.round(used * 10) / 10}%`;
}

function MeterNumbers({
  w,
  nowMs,
  showRemaining,
}: {
  w: UsageQuotaWindow;
  nowMs: number;
  showRemaining: boolean;
}) {
  const { L, resolvedLocale } = useI18n();
  return (
    <>
      {quotaNotStarted(w, nowMs) ? (
        <span className="usage-quota-reset">{L("尚未开始", "Not started")}</span>
      ) : (
        w.resetsAt && <span className="usage-quota-reset">{fmtResetCountdown(w.resetsAt, nowMs, resolvedLocale)}</span>
      )}
      <span className="usage-quota-pct">{pctText(w, showRemaining, L)}</span>
    </>
  );
}

function MergedQuotaRowView({
  row,
  onOpenAccountSettings,
  nowMs,
  showRemaining,
  maskAccountName,
}: Omit<MergedQuotaCardProps, "rows" | "refreshing" | "onRefreshAll"> & { row: MergedQuotaRow }) {
  const { L } = useI18n();
  const { card } = row;
  const label = mergedRowLabel(row, L);
  const accountDisplay = accountDisplayOf(card, maskAccountName);
  const windows = card.windows ?? [];
  const meters = windows.filter((w) => !w.display);
  const balance = (card.balance || "").trim();
  const details = windows.filter((w) => w.display && w.display.trim() !== balance);
  const primary = meters[0];
  const hasAnyPace = meters.some((w) => computeQuotaPace(w, showRemaining, nowMs) !== null);

  return (
    <div className="usage-quota-merged-row" id={card.accountId ? "quota-" + card.accountId : undefined}>
      <div className="usage-quota-merged-head">
        <div className="usage-quota-merged-title">
          <span className="usage-quota-merged-icon"><QuotaProviderIcon provider={card.provider} size={15} /></span>
          <span className="usage-quota-merged-name">{label}</span>
          {card.plan && <span className="usage-quota-plan">{card.plan}</span>}
          {accountDisplay && (
            <span className="usage-quota-acct" title={maskAccountName ? undefined : accountDisplay}>{accountDisplay}</span>
          )}
        </div>
        <div className="usage-quota-merged-nums">
          {balance && <span className="usage-quota-balance">{balance}</span>}
          {primary && <MeterNumbers w={primary} nowMs={nowMs} showRemaining={showRemaining} />}
          {card.accountId && onOpenAccountSettings && (
            <button
              type="button"
              className="usage-pill-btn"
              onClick={() => onOpenAccountSettings({ kind: "account", id: card.accountId! })}
            >
              {L("管理", "Manage")}
            </button>
          )}
        </div>
      </div>

      {meters.map((w, idx) => {
        const used = Math.min(100, Math.max(0, w.usedPercent || 0));
        const rem = Math.max(0, Math.round((100 - used) * 10) / 10);
        const fillPct = showRemaining ? rem : Math.round(used * 10) / 10;
        const pace = computeQuotaPace(w, showRemaining, nowMs);
        return (
          <div key={`${w.name}-${idx}`} className="usage-quota-merged-meter" title={pace?.tooltip}>
            {idx > 0 && (
              <div className="usage-quota-win-head">
                <span className="usage-quota-win-name">{w.name}</span>
                <span className="usage-quota-win-nums">
                  <MeterNumbers w={w} nowMs={nowMs} showRemaining={showRemaining} />
                </span>
              </div>
            )}
            <QuotaBar
              fillPct={fillPct}
              tone={quotaTone(used)}
              pace={pace}
              reservePaceSlot={hasAnyPace}
            />
          </div>
        );
      })}

      {details.map((w, idx) => (
        <div key={`${w.name}-${idx}`} className="usage-quota-merged-detail">{w.display}</div>
      ))}
      {card.error && <div className="usage-quota-merged-detail is-err">{card.error}</div>}
      {meters.length === 0 && !balance && details.length === 0 && !card.error && (
        <div className="usage-quota-merged-detail">
          {L("暂无缓存额度，点击右上角刷新", "No cached quota yet — click refresh")}
        </div>
      )}
    </div>
  );
}

export function MergedQuotaCard({
  onOpenAccountSettings,
  rows,
  nowMs,
  showRemaining,
  maskAccountName,
  refreshing,
  onRefreshAll,
}: MergedQuotaCardProps) {
  const { L } = useI18n();
  return (
    <div className="usage-quota-card usage-quota-merged">
      <div className="usage-quota-top">
        <div className="usage-quota-brand">
          <span className="usage-quota-brand-icon"><Coins size={16} strokeWidth={1.9} /></span>
          <div className="usage-quota-meta">
            <div className="usage-quota-name-row">
              <span className="usage-quota-name">{L("CLI 积分与余额", "CLI Credits & Balances")}</span>
              <span className="usage-quota-plan">{rows.length}</span>
            </div>
            <span className="usage-quota-acct">
              {L("所有 CLI 积分池与 API 余额汇总", "All CLI credit pools and API balances")}
            </span>
          </div>
        </div>
        <div className="usage-quota-right">
          <button
            type="button"
            className="icon-btn"
            style={{ width: 26, height: 26 }}
            title={L("刷新全部积分与余额", "Refresh all credits & balances")}
            onClick={onRefreshAll}
            disabled={refreshing}
          >
            <RefreshSpinner active={refreshing} size={12.5} />
          </button>
        </div>
      </div>
      <div className="usage-quota-merged-rows">
        {rows.map((row) => (
          <MergedQuotaRowView
            key={`${row.card.provider}-${row.card.accountId ?? row.card.account ?? ""}`}
            row={row}
            onOpenAccountSettings={onOpenAccountSettings}
            nowMs={nowMs}
            showRemaining={showRemaining}
            maskAccountName={maskAccountName}
          />
        ))}
      </div>
    </div>
  );
}
