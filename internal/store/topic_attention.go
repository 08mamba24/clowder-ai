package store

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

type topicAttentionTarget struct {
	messageID string
	agentID   string
	at        *time.Time
}

func needsAttentionTarget(t Topic) bool {
	if t.Archived {
		return false
	}
	return t.Status == TopicNeedsReply || t.Status == TopicError || strings.TrimSpace(t.NeedsReplyNote) != ""
}

func (s *Store) hydrateTopicAttentionTargets(ctx context.Context, topics []Topic) error {
	attentionByTopic, err := s.listTopicAttentionTargetsByIDs(ctx, topics)
	if err != nil {
		return err
	}
	for i := range topics {
		if target, ok := attentionByTopic[topics[i].ID]; ok {
			topics[i].AttentionMessageID = target.messageID
			topics[i].AttentionAgentID = target.agentID
			topics[i].AttentionAt = target.at
		}
	}
	return nil
}

func (s *Store) hydrateTopicAttentionTarget(ctx context.Context, t *Topic) error {
	if t == nil || !needsAttentionTarget(*t) {
		return nil
	}
	attentionByTopic, err := s.listTopicAttentionTargetsByIDs(ctx, []Topic{*t})
	if err != nil {
		return err
	}
	if target, ok := attentionByTopic[t.ID]; ok {
		t.AttentionMessageID = target.messageID
		t.AttentionAgentID = target.agentID
		t.AttentionAt = target.at
	}
	return nil
}

type topicAttentionSignal struct {
	seq         int
	messageID   string
	agentID     string
	pingReason  string
	pendingCard bool
	updatedAt   string
	createdAt   string
}

func newTopicAttentionTarget(messageID, agentID, updatedAtRaw, createdAtRaw string) topicAttentionTarget {
	tsRaw := strings.TrimSpace(updatedAtRaw)
	if tsRaw == "" {
		tsRaw = strings.TrimSpace(createdAtRaw)
	}
	var atPtr *time.Time
	if parsed := parseStoreTime(tsRaw); !parsed.IsZero() {
		atPtr = &parsed
	}
	return topicAttentionTarget{
		messageID: messageID,
		agentID:   strings.TrimSpace(agentID),
		at:        atPtr,
	}
}

func (s *Store) listTopicAttentionTargetsByIDs(ctx context.Context, topics []Topic) (map[string]topicAttentionTarget, error) {
	statusByTopic := make(map[string]TopicStatus)
	noteByTopic := make(map[string]string)
	attentionIDs := make([]string, 0)
	for i := range topics {
		if !needsAttentionTarget(topics[i]) {
			continue
		}
		statusByTopic[topics[i].ID] = topics[i].Status
		note := strings.TrimSpace(topics[i].NeedsReplyNote)
		if note == "" {
			note = strings.TrimSpace(topics[i].StatusNote)
		}
		noteByTopic[topics[i].ID] = note
		attentionIDs = append(attentionIDs, topics[i].ID)
	}
	out := make(map[string]topicAttentionTarget, len(attentionIDs))
	if len(attentionIDs) == 0 {
		return out, nil
	}
	for start := 0; start < len(attentionIDs); start += topicBatchQueryChunkSize {
		end := min(start+topicBatchQueryChunkSize, len(attentionIDs))
		chunk := attentionIDs[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		// perf:allow chunked IN-clause batch query (max topicBatchQueryChunkSize IDs per query)
		rows, err := s.db.QueryContext(ctx, `
			SELECT m.topic_id, m.seq, m.id, m.channel, m.agent_id, m.sender_type, m.status,
			       m.ping_reason, m.routing_note, m.approval_id, m.updated_at, m.created_at,
			       COALESCE(a.status, '')
			FROM messages m
			LEFT JOIN approvals a ON a.id = m.approval_id AND m.approval_id != ''
			WHERE m.topic_id IN (`+placeholders(len(chunk))+`)
			  AND (
				(+m.channel != 'dm' AND (
					m.ping_reason != ''
					OR m.status IN ('error', 'interrupted')
					OR (m.sender_type = 'event' AND m.routing_note != '')
					OR (m.approval_id != '' AND COALESCE(a.status, '') = 'pending')
				))
				OR (+m.channel = 'dm' AND (
					m.status IN ('error', 'interrupted')
					OR m.ping_reason != ''
				))
			  )
			ORDER BY m.topic_id ASC, m.seq DESC`, args...)
		if err != nil {
			return nil, err
		}
		errorTargets := make(map[string]topicAttentionTarget)
		publicSignals := make(map[string]topicAttentionSignal)
		dmPings := make(map[string]topicAttentionSignal)
		for rows.Next() {
			var (
				topicID, msgID, channelRaw, agentID, senderRaw, statusRaw                       string
				pingReason, routingNote, approvalID, updatedAtRaw, createdAtRaw, approvalStatus string
				seq                                                                             int
			)
			if err := rows.Scan(&topicID, &seq, &msgID, &channelRaw, &agentID, &senderRaw, &statusRaw,
				&pingReason, &routingNote, &approvalID, &updatedAtRaw, &createdAtRaw, &approvalStatus); err != nil {
				_ = rows.Close()
				return nil, err
			}
			isDM := MessageChannel(channelRaw) == ChannelDM
			msgStatus := MessageStatus(statusRaw)
			if statusByTopic[topicID] == TopicError {
				if _, done := errorTargets[topicID]; done {
					continue
				}
				if msgStatus != StatusError && msgStatus != StatusInterrupted {
					continue
				}
				// Keep DM error summaries privacy-safe (ADR 006): never expose DM message IDs.
				targetMsgID := msgID
				if isDM {
					targetMsgID = ""
				}
				errorTargets[topicID] = newTopicAttentionTarget(targetMsgID, agentID, updatedAtRaw, createdAtRaw)
				continue
			}
			if isDM {
				if msgStatus == StatusError || msgStatus == StatusInterrupted || strings.TrimSpace(pingReason) == "" {
					continue
				}
				if _, seen := dmPings[topicID]; !seen {
					dmPings[topicID] = topicAttentionSignal{
						seq: seq, agentID: agentID, pingReason: pingReason,
						updatedAt: updatedAtRaw, createdAt: createdAtRaw,
					}
				}
				continue
			}
			if _, seen := publicSignals[topicID]; seen {
				continue
			}
			pendingCard := strings.TrimSpace(approvalID) != "" && ApprovalStatus(approvalStatus) == ApprovalPending
			isSignal := strings.TrimSpace(pingReason) != "" ||
				msgStatus == StatusInterrupted ||
				(SenderType(senderRaw) == SenderEvent && strings.TrimSpace(routingNote) != "") ||
				pendingCard
			if !isSignal {
				continue
			}
			publicSignals[topicID] = topicAttentionSignal{
				seq: seq, messageID: msgID, agentID: agentID, pingReason: pingReason,
				pendingCard: pendingCard, updatedAt: updatedAtRaw, createdAt: createdAtRaw,
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()

		var fallbackTopics []string
		for _, id := range chunk {
			if statusByTopic[id] == TopicError {
				if target, ok := errorTargets[id]; ok {
					out[id] = target
				}
				continue
			}
			sig, hasSig := publicSignals[id]
			// A DM-origin ping (note set from a DM turn) must never expose the DM
			// message ID; jump to the latest public agent reply instead unless a
			// newer public signal or pending approval card exists.
			if dm, hasDM := dmPings[id]; hasDM && noteTracksPingReason(noteByTopic[id], dm.pingReason) &&
				(!hasSig || (dm.seq > sig.seq && !sig.pendingCard)) {
				fallbackTopics = append(fallbackTopics, id)
				continue
			}
			if hasSig {
				out[id] = newTopicAttentionTarget(sig.messageID, sig.agentID, sig.updatedAt, sig.createdAt)
			}
		}
		if len(fallbackTopics) > 0 {
			fallbacks, err := s.latestPublicAgentMessagesByTopicIDs(ctx, fallbackTopics)
			if err != nil {
				return nil, err
			}
			for _, id := range fallbackTopics {
				if target, ok := fallbacks[id]; ok {
					out[id] = target
					continue
				}
				if sig, ok := publicSignals[id]; ok {
					out[id] = newTopicAttentionTarget(sig.messageID, sig.agentID, sig.updatedAt, sig.createdAt)
				}
			}
		}
	}
	return out, nil
}

func (s *Store) latestPublicAgentMessagesByTopicIDs(ctx context.Context, topicIDs []string) (map[string]topicAttentionTarget, error) {
	out := make(map[string]topicAttentionTarget, len(topicIDs))
	args := make([]any, len(topicIDs))
	for i, id := range topicIDs {
		args[i] = id
	}
	// perf:allow chunked IN-clause batch query (max topicBatchQueryChunkSize IDs per query)
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.topic_id, m.id, m.agent_id, m.updated_at, m.created_at
		FROM messages m
		JOIN (
			SELECT topic_id, MAX(seq) AS max_seq
			FROM messages
			WHERE topic_id IN (`+placeholders(len(topicIDs))+`)
			  AND +channel != 'dm'
			  AND +sender_type = 'agent'
			  AND status = 'complete'
			  AND TRIM(content) != ''
			GROUP BY topic_id
		) latest ON latest.topic_id = m.topic_id AND latest.max_seq = m.seq
		WHERE +m.channel != 'dm'`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var topicID, msgID, agentID, updatedAtRaw, createdAtRaw string
		if err := rows.Scan(&topicID, &msgID, &agentID, &updatedAtRaw, &createdAtRaw); err != nil {
			return nil, err
		}
		out[topicID] = newTopicAttentionTarget(msgID, agentID, updatedAtRaw, createdAtRaw)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func noteTracksPingReason(note, reason string) bool {
	note = strings.TrimSpace(note)
	reason = strings.TrimSpace(reason)
	if note == "" || reason == "" {
		return false
	}
	if pingSummaryMatchesReason(note, reason) {
		return true
	}
	for _, marker := range []string{" @了你：", "@了你：", " mentioned you: ", "Mentioned you: "} {
		idx := strings.Index(note, marker)
		if idx < 0 {
			continue
		}
		if pingSummaryMatchesReason(note[idx+len(marker):], reason) {
			return true
		}
	}
	return false
}

func pingSummaryMatchesReason(summary, reason string) bool {
	summary = strings.Join(strings.Fields(summary), " ")
	reason = strings.Join(strings.Fields(reason), " ")
	if summary == "" || reason == "" {
		return false
	}
	if summary == reason {
		return true
	}
	truncated := strings.HasSuffix(summary, "…") || strings.HasSuffix(summary, "...")
	base := strings.TrimSuffix(strings.TrimSuffix(summary, "…"), "...")
	base = strings.TrimSpace(base)
	if base == "" {
		return false
	}
	if strings.Contains(reason, base) && utf8.RuneCountInString(base) >= 4 {
		return true
	}
	return truncated && strings.HasPrefix(reason, base) && utf8.RuneCountInString(base) >= 2
}
