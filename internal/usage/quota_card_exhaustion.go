package usage

import "time"

// DirectCardExhaustion reports whether a cached standalone direct quota card (e.g. the
// "zai" GLM Coding Plan) currently has an exhausted timed window, and the latest reset
// time among those windows. Elapsed windows are zeroed first so a reset window no longer
// reads as exhausted even before the next probe. ok=false means no usable card is cached.
func (qs *QuotaService) DirectCardExhaustion(provider string, now time.Time) (exhausted bool, resetAt *time.Time, ok bool) {
	exhausted, resetAt, _, ok = qs.DirectCardExhaustionSnapshot(provider, now)
	return exhausted, resetAt, ok
}

// DirectCardExhaustionSnapshot is DirectCardExhaustion plus the effective snapshot
// timestamp of the underlying card data. Callers use snapshotAt to tell a fresh healthy
// reading (e.g. after a top-up) apart from a stale mirror that predates a runtime failure.
func (qs *QuotaService) DirectCardExhaustionSnapshot(provider string, now time.Time) (exhausted bool, resetAt *time.Time, snapshotAt time.Time, ok bool) {
	if qs == nil {
		return false, nil, time.Time{}, false
	}
	qs.mu.Lock()
	card, cached := qs.cached[provider]
	cachedAt := qs.cachedAt[provider]
	qs.mu.Unlock()
	if !cached || card.Error != "" || len(card.Windows) == 0 {
		return false, nil, time.Time{}, false
	}
	snapshotAt = cachedAt
	if card.ReadAt != nil && !card.ReadAt.IsZero() && (snapshotAt.IsZero() || card.ReadAt.Before(snapshotAt)) {
		snapshotAt = card.ReadAt.UTC()
	}
	card = adjustElapsedWindows(card, now)
	exhausted = card.Held
	var latest *time.Time
	for _, w := range card.Windows {
		if w.Display != "" && w.UsedPercent == 0 {
			continue
		}
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if w.UsedPercent >= 99.5 {
			exhausted = true
			if w.ResetsAt != nil && (latest == nil || w.ResetsAt.After(*latest)) {
				cp := w.ResetsAt.UTC()
				latest = &cp
			}
		}
	}
	return exhausted, latest, snapshotAt, true
}
