package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

// ErrGuestDispatch is returned when a guest turn attempts to use a tool that
// can wake or assign work. Read-only tools continue to work in guest turns.
var ErrGuestDispatch = errors.New("guest turn cannot dispatch work")

func (e *Engine) isGuestTopicAgent(topicID, agentID string) bool {
	topic, err := e.store.GetTopic(context.Background(), strings.TrimSpace(topicID))
	if err != nil {
		return false
	}
	lead := strings.TrimSpace(topic.LeadAgentID)
	if lead == "" || lead == strings.TrimSpace(agentID) {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.slots[slotKey{topicID: topic.ID, agentID: strings.TrimSpace(agentID)}]; s != nil && s.busy {
		return s.activeGuest
	}
	return false
}

func (e *Engine) markTaskGuestLocked(task *queuedTask, topic store.Topic, slot *agentSlot) {
	if task == nil || !guestWakePath(*task) {
		return
	}
	if task == nil || strings.TrimSpace(topic.LeadAgentID) == "" || strings.TrimSpace(topic.LeadAgentID) == strings.TrimSpace(task.agentID) {
		return
	}
	if slot == nil || !slot.busy || slot.activeGuest {
		task.guest = true
	}
}

func guestWakePath(task queuedTask) bool {
	return task.replyChannel == store.ChannelDM || task.trigger.SenderType == store.SenderEvent || task.trigger.SenderType == store.SenderSchedule
}

func (e *Engine) currentGuestTurn(topicID, agentID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.slots[slotKey{topicID: strings.TrimSpace(topicID), agentID: strings.TrimSpace(agentID)}]; s != nil {
		return s.busy && s.activeGuest
	}
	for _, rs := range e.remoteSlots[slotKey{topicID: strings.TrimSpace(topicID), agentID: strings.TrimSpace(agentID)}] {
		if rs != nil && rs.guest {
			return true
		}
	}
	return false
}

func (e *Engine) dispatchToolError(ctx context.Context, topicID, agentID, tool string) error {
	if !e.currentGuestTurn(topicID, agentID) {
		return nil
	}
	homeID, homeErr := e.resolveMainTopic(ctx, agentID)
	if homeErr != nil || homeID == "" {
		return fmt.Errorf("%w: 当前回合是 guest，只读工具可用，无法使用 %s；无法解析主话题，请回主话题后重试", ErrGuestDispatch, tool)
	}
	return fmt.Errorf("%w: 当前回合是 guest，只读工具可用，无法使用 %s；请回主话题 %s", ErrGuestDispatch, tool, homeID)
}

func (e *Engine) resolveMainTopic(ctx context.Context, agentID string) (string, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return "", errors.New("agent id is required to resolve the main topic")
	}
	e.hooks.mu.RLock()
	resolver := e.hooks.prompts.mainTopic
	e.hooks.mu.RUnlock()
	if resolver != nil {
		if id := strings.TrimSpace(resolver(agentID)); id != "" {
			if topic, err := e.store.GetTopic(ctx, id); err == nil && !topic.Archived && strings.TrimSpace(topic.LeadAgentID) == agentID {
				return topic.ID, nil
			}
		}
	}
	topics, err := e.store.ListTopicsPage(ctx, "", store.TopicListOptions{})
	if err != nil {
		return "", err
	}
	var best store.Topic
	for _, topic := range topics {
		if topic.Archived || strings.TrimSpace(topic.LeadAgentID) != agentID {
			continue
		}
		if best.ID == "" || topic.LastActivityAt.After(best.LastActivityAt) ||
			(topic.LastActivityAt.Equal(best.LastActivityAt) && topic.UpdatedAt.After(best.UpdatedAt)) {
			best = topic
		}
	}
	if best.ID == "" {
		return "", fmt.Errorf("no active lead topic for agent %q", agentID)
	}
	return best.ID, nil
}

// routePeerTarget resolves the target topic for peer-send. Topics without a
// lead are legacy open topics and retain their existing behavior.
func (e *Engine) routePeerTarget(ctx context.Context, topic store.Topic, agentID string) (store.Topic, bool, error) {
	agentID = strings.TrimSpace(agentID)
	if strings.TrimSpace(topic.LeadAgentID) == "" || topic.LeadAgentID == agentID || e.isAgentActive(topic.ID, agentID) {
		return topic, false, nil
	}
	homeID, err := e.resolveMainTopic(ctx, agentID)
	if err != nil {
		return store.Topic{}, false, fmt.Errorf("无法解析 @%s 的主话题，拒绝在「%s」(%s) 内唤醒：%w", agentID, topic.Title, topic.ID, err)
	}
	home, err := e.store.GetTopic(ctx, homeID)
	if err != nil {
		return store.Topic{}, false, fmt.Errorf("读取 @%s 主话题 %q 失败: %w", agentID, homeID, err)
	}
	return home, true, nil
}

func prependPeerSourceReference(source store.Topic, content string) string {
	return fmt.Sprintf("[来源话题：%s (%s)]\n%s", strings.TrimSpace(source.Title), source.ID, strings.TrimSpace(content))
}
