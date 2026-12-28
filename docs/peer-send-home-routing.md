# Peer send 主话题与 guest 规则

| 身份 | peer send / handoff | emit / schedule |
|---|---|---|
| 话题 lead | 在目标话题唤醒 | 在目标话题唤醒，普通回合 |
| 持有目标话题活跃 slot | 在目标话题追加或 steer | 在目标话题追加或 steer，普通回合 |
| 其它成员 | peer send 与 handoff 投到该成员主话题 | 目标话题唤醒并标为 guest |

- 无 lead 的历史开放话题保留原有同话题行为，避免改变未纳入治理的旧数据。
- 主话题先取 composition root 注册的 companion `topicId`，仅当该话题未归档且 `lead_agent_id` 等于目标成员时生效。
- 若配置主话题不可用，取当前未归档、`lead_agent_id` 等于目标成员且 `last_activity_at` 最新的话题，时间相同再比较 `updated_at`。
- 两种解析都失败时，peer send 显式报错，不静默在来源话题唤醒。消息重路由时正文首行携带来源标题与 ID，DM 出入镜像和回复语义保持不变。
- guest 在 `enqueue` 入槽前判定，只有 lead 之外的 event、schedule 或 DM 唤醒路径进入 guest。当前 slot 保存 guest 标志，热交接通过 `ActiveSlot.Guest` 传递。
- guest 仍可使用只读工具。实际派单入口拒绝 `topic spawn`、`handoff`、`schedule propose`、`emit` 到其它话题和 `peer send`，错误指向可解析的主话题。
- lead 与活跃 slot 持有者不进入 guest，既有派单和交接门保持原语义。
