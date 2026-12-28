package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
)

const dmQueueHintDebounce = 200 * time.Millisecond

type dmQueueHintState struct {
	count   int
	targets map[string]int
	senders map[string]int
	timer   *time.Timer
}

// noteDMQueueFull coalesces silent/queued DM drops caused by a full member queue
// into one merged system notice per topic instead of losing them silently.
func (e *Engine) noteDMQueueFull(topicID, targetAgentID, fromAgentName, sourceMsgID string) {
	topicID = strings.TrimSpace(topicID)
	targetAgentID = strings.TrimSpace(targetAgentID)
	if e == nil || topicID == "" {
		return
	}
	fromLabel := strings.TrimSpace(fromAgentName)
	if fromLabel == "" {
		fromLabel = "agent"
	}
	e.dmQueueHintMu.Lock()
	if e.dmQueueHints == nil {
		e.dmQueueHints = map[string]*dmQueueHintState{}
	}
	st := e.dmQueueHints[topicID]
	if st == nil {
		st = &dmQueueHintState{
			targets: map[string]int{},
			senders: map[string]int{},
		}
		e.dmQueueHints[topicID] = st
		st.timer = time.AfterFunc(dmQueueHintDebounce, func() {
			e.flushDMQueueHint(topicID)
		})
	}
	st.count++
	if targetAgentID != "" {
		st.targets[targetAgentID]++
	}
	st.senders[fromLabel]++
	e.dmQueueHintMu.Unlock()
	applog.Warn("engine", "dm.queue_full",
		"topic", applog.ShortID(topicID),
		"target", targetAgentID,
		"from", fromLabel,
		"source", sourceMsgID,
	)
}

func (e *Engine) dmQueueTargetLabel(targetAgentID string) string {
	if e == nil || e.store == nil || targetAgentID == "" {
		return targetAgentID
	}
	ag, err := e.store.GetAgent(context.Background(), targetAgentID)
	if err != nil {
		return targetAgentID
	}
	if name := strings.TrimSpace(ag.DisplayName); name != "" {
		return name
	}
	return targetAgentID
}

func (e *Engine) flushDMQueueHint(topicID string) {
	e.dmQueueHintMu.Lock()
	st := e.dmQueueHints[topicID]
	if st == nil {
		e.dmQueueHintMu.Unlock()
		return
	}
	delete(e.dmQueueHints, topicID)
	e.dmQueueHintMu.Unlock()

	loc := e.resolvedLocale(context.Background())
	targetKeys := make([]string, 0, len(st.targets))
	for k := range st.targets {
		targetKeys = append(targetKeys, k)
	}
	sort.Strings(targetKeys)
	targetParts := make([]string, 0, len(targetKeys))
	for _, k := range targetKeys {
		targetParts = append(targetParts, fmt.Sprintf("@%s×%d", e.dmQueueTargetLabel(k), st.targets[k]))
	}
	senderKeys := make([]string, 0, len(st.senders))
	for k := range st.senders {
		senderKeys = append(senderKeys, k)
	}
	sort.Strings(senderKeys)

	var text string
	if i18n.IsEnglish(loc) {
		text = fmt.Sprintf("DM reply not delivered: member queue full (%d message(s), targets %s, from %s). Please retry later or forward manually.",
			st.count, strings.Join(targetParts, ", "), strings.Join(senderKeys, ", "))
	} else {
		text = fmt.Sprintf("私聊回复未送达：目标成员队列已满（共 %d 条，目标 %s，来自 %s），请稍后重试或手动转发。",
			st.count, strings.Join(targetParts, "、"), strings.Join(senderKeys, "、"))
	}
	e.publishSystemNotice(topicID, text)
	applog.Info("engine", "dm.queue_full.merged", "topic", applog.ShortID(topicID), "count", st.count, "targets", strings.Join(targetKeys, ","))
}
