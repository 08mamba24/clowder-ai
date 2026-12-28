# Peer send 主话题与 guest 规则

| 身份 | peer send / handoff | emit / schedule |
|---|---|---|
| 话题 lead | 在目标话题唤醒 | 在目标话题唤醒，普通回合 |
| 持有目标话题活跃 slot | 在目标话题追加或 steer | 在目标话题追加或 steer，普通回合 |
| 其它成员 | peer send 与 handoff 投到该成员主话题 | 目标话题唤醒并标为 guest |

- 无 lead 话题按「目标成员不是 lead」处理，先投主话题，无法解析时显式报错。
- 主话题先取 `companion/config.json` 的 `mainTopicIds[agentId]` 锚点，锚点仅当未归档且 `lead_agent_id` 等于目标成员时生效。
- 首批总控锚点为 `67281a3d -> ecd0cfa0-3ad3-4c8e-8d95-e8b8f50ad102`，无锚点成员再走最近活跃 lead 话题回退。
- 配置加载时会补种缺失的首批总控锚点，显式配置值优先保留。
- 若配置主话题不可用，取当前未归档、`lead_agent_id` 等于目标成员且 `last_activity_at` 最新的话题，时间相同再比较 `updated_at`。
- 两种解析都失败时，peer send 显式报错，不静默在来源话题唤醒。消息重路由时正文首行携带来源标题与 ID，DM 出入镜像和回复语义保持不变。
- guest 在 `enqueue` 入槽前判定，lead 之外的 event、schedule、DM 和 handoff 回落路径进入 guest。当前 slot 保存 guest 标志，热交接通过 `ActiveSlot.Guest` 传递。
- guest 仍可使用只读工具。实际派单入口拒绝 `topic spawn`、`handoff`、`schedule propose`、`emit` 到其它话题和 `peer send`，错误指向可解析的主话题。
- lead 与活跃 slot 持有者不进入 guest，既有派单和交接门保持原语义。
- 并行 handoff 混合路由时，各目标保留自己的 dispatch 与 `--then`，跨话题目标按各自话题回传。
