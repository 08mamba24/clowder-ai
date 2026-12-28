package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 切流门禁（cutover gate）：clowder stop / restart / reload / update 只允许
// hotfix 常驻话题调用。策略文件 ~/.clowder-l/cutover.json：
//
//	{"allow_topics": ["<topic-uuid>", ...]}
//
// 判定顺序：
//  1. 文件不存在 → 门禁未启用，放行（人类终端 / 旧装机兼容）
//  2. 文件存在但读取或解析失败 → fail-closed，拒绝并报出文件路径与原因
//  3. CLOWDER_TOPIC_ID 为空 → 人类终端 / 非猫上下文，放行
//  4. 调用话题在 allow_topics 内 → 放行；否则拒绝并指路 handoff 投单
//
// 门禁只挂在 dispatchHostCommand 的四个 case 之前：--force 只绕忙闲检查
// （checkWorkingGuard），不绕身份门；start / serve 不拦。内部回退链
// （runReloadCLI 直调 runRestartCLI、update 的 rollbackUpdatedBinary 与
// spawnWaitIdleRestartHelper）不经 dispatch，天然不受影响；spawn 子进程
// 原样继承 CLOWDER_TOPIC_ID，同样放行。
//
// 边界（2026-12-28 独立 review）：门禁身份锚定 CLOWDER_TOPIC_ID 环境变量，属防误用
// 护栏而非对抗边界——进程可自清该变量，clowder start / service restart 亦可等效重启；
// 策略锚定 CLOWDER_DATA_PATH 目录（与 clowder.db 同目录，隔离 HOME 亦生效）；
// 无该 env 时回退用户主目录 ~/.clowder-l/cutover.json。

type cutoverPolicy struct {
	AllowTopics []string `json:"allow_topics"`
}

// cutoverRejection 是门禁拒绝结果；message 恰为两行文本（含尾换行），
// 由调用方原样写到 stderr，再以 cliExitCodeError 非零退出。
type cutoverRejection struct {
	message string
}

func isCutoverGatedCommand(sub string) bool {
	switch sub {
	case "stop", "restart", "reload", "update":
		return true
	}
	return false
}

// defaultCutoverPolicyPath 解析策略路径：CLOWDER_DATA_PATH 非空时锚定其所在目录
// （与 clowder.db 同目录，猫 shell 必注入、人类终端没有，与 CLOWDER_TOPIC_ID 同一套
// 身份信号，隔离 HOME 亦生效）；未注入时回退用户主目录。不读 --data flag：门禁判
// 「谁在调」不判「调哪个库」。
func defaultCutoverPolicyPath() (string, error) {
	if v := strings.TrimSpace(os.Getenv("CLOWDER_DATA_PATH")); v != "" {
		return filepath.Join(filepath.Dir(v), "cutover.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".clowder-l", "cutover.json"), nil
}

// loadCutoverPolicy 读取策略文件。enabled=false 表示文件不存在（门禁未启用）。
func loadCutoverPolicy(path string) (*cutoverPolicy, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, true, fmt.Errorf("读取失败: %w", err)
	}
	var policy cutoverPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return nil, true, fmt.Errorf("解析失败: %w", err)
	}
	return &policy, true, nil
}

// cutoverGateRejection 用默认策略路径与 CLOWDER_TOPIC_ID 环境变量判定当前调用，
// 是 dispatchHostCommand 的挂载入口。返回 nil 表示放行。
func cutoverGateRejection(command string) *cutoverRejection {
	path, err := defaultCutoverPolicyPath()
	if err != nil {
		return &cutoverRejection{message: fmt.Sprintf(
			"切流门禁：无法定位用户主目录（%v），策略文件不可读，已拒绝 clowder %s（fail-closed）\n切流只走 hotfix 话题（请修复 HOME 后重试），请 handoff 投单\n",
			err, command,
		)}
	}
	return cutoverGateRejectionFor(path, os.Getenv("CLOWDER_TOPIC_ID"), command)
}

// cutoverGateRejectionFor 是门禁的纯判定核心，策略路径与调用者身份均可注入，便于测试。
func cutoverGateRejectionFor(policyPath, topicID, command string) *cutoverRejection {
	policy, enabled, err := loadCutoverPolicy(policyPath)
	if err != nil {
		return &cutoverRejection{message: fmt.Sprintf(
			"切流门禁：策略文件 %s 不可用（%v），已拒绝 clowder %s（fail-closed）\n切流只走 hotfix 话题（策略文件损坏，需人工修复或删除后重试），请 handoff 投单\n",
			policyPath, err, command,
		)}
	}
	if !enabled {
		return nil
	}
	topic := strings.TrimSpace(topicID)
	if topic == "" {
		// 人类终端 / 非猫上下文：放行。
		return nil
	}
	for _, allowed := range policy.AllowTopics {
		if strings.TrimSpace(allowed) == topic {
			return nil
		}
	}
	// 指路语取首个非空白项；空白项永远不可能匹配非空 topic，全空白并入空名单分支。
	firstAllowed := ""
	for _, allowed := range policy.AllowTopics {
		if v := strings.TrimSpace(allowed); v != "" {
			firstAllowed = v
			break
		}
	}
	if firstAllowed == "" {
		return &cutoverRejection{message: fmt.Sprintf(
			"切流门禁：策略文件 %s 的 allow_topics 为空，话题 %s 不在放行名单，已拒绝 clowder %s\n切流只走 hotfix 话题（allow_topics 为空，请先在策略中登记 hotfix 话题），请 handoff 投单\n",
			policyPath, topic, command,
		)}
	}
	return &cutoverRejection{message: fmt.Sprintf(
		"切流门禁：当前话题 %s 不在 %s 的 allow_topics，已拒绝 clowder %s\n切流只走 hotfix 话题 %s，请 handoff 投单\n",
		topic, policyPath, command, firstAllowed,
	)}
}

// cutoverAuditReason 在放行的猫上下文中为 HandoverRequest.Reason 追加来源话题
// （如 "clowder reload [topic 782f...]"）便于服务端审计；人类终端不带话题则原样返回。
func cutoverAuditReason(reason string) string {
	if tid := strings.TrimSpace(os.Getenv("CLOWDER_TOPIC_ID")); tid != "" {
		return reason + " [topic " + tid + "]"
	}
	return reason
}
