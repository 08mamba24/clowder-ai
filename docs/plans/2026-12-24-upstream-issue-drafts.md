# 上游 issue 草稿（2026-12-24，素狸；三份，已提交 [#2543](https://github.com/zts212653/clowder-ai/issues/2543) / [#2544](https://github.com/zts212653/clowder-ai/issues/2544) / [#2545](https://github.com/zts212653/clowder-ai/issues/2545)）

- **来源**：Go v2 迁移评估的实测——档位回归 §9.11、跨话题协作 §9.12、审批流 §9.13（见[评估文档](./2026-12-24-go-v2-migration-workload.md)）。
- **状态**：**已提交**（2026-12-24 19:37 UTC，账号 08mamba24）：草稿 1 → [#2543](https://github.com/zts212653/clowder-ai/issues/2543)、草稿 2 → [#2544](https://github.com/zts212653/clowder-ai/issues/2544)、草稿 3 → [#2545](https://github.com/zts212653/clowder-ai/issues/2545)，#2543 已关闭（#2546 修复，素狸复验通过）、#2544 / #2545 OPEN。**上游 19:41 UTC 已逐条确认**（协作者 `liu-zhengdong`，发出后 4 分钟）：#2543「已对照代码确认，正在排查防循环边界并补齐排队兜底与回归测试」→ 20:08 UTC 由 #2546 修复合入 main `6a6a6daeff`、issue 关闭，素狸复验红→绿成立；#2544、#2545「涉及取舍，需先和项目作者商量评估后再给结论」。素狸随后在 #2543 下补了一条评论（仓内两处降级先例、一层深度的实测表现、未实测的来回触发边界）。发前四道都过了：main `8e06dea5fd` 的 16 处行号由霜闪逐个 `git show` 核过；口径按 `fcaf298fed`；铲屎官未叫停；正文已去标识。发出前查重（request_permission / ask_user / mirrorQuietDMReply / effort_unsupported / steer 等关键词，含已关闭 issue）无重复。
- **发出版与草稿的差别**：去掉脚手架行与文件级头尾；草稿 2 的「该由上游定」改成对维护者说话的「想看维护者的意向」，交叉引用 [#2543](https://github.com/zts212653/clowder-ai/issues/2543)，并补了一句「方向 A 若要做估计要先走 RFC」；草稿 1 补了一句「需要的话可以补最小复现单测」。标签因无仓库权限没带上（`--label` 失败后回退）。
- **复现环境（三份共用，已去标识）**：macOS arm64；clowder 由 main `8e06dea5fd` 自行构建（`clowder version` → `clowder dev (darwin/arm64)`）；mcode 0.8.8 经 ACP 接入，用的是官方 mcode 插件 PR（zts212653/clowder-ai-plugins#1，待合并）的一个只差二进制名的追踪包装；独立临时数据目录；`DO_NOT_TRACK=1`。
- **提交后回填**：✅ 已回填（本文件各草稿标题下、提交清单 §3.3、评估文档 §9.11 / §9.12）。

---

## 草稿 1 · [Bug] 跨话题私聊的「静默回镜」在不支持 steer 的 ACP 适配器上既不注入也不排队，原作者收不到回复

对应提交清单 I2。issue 号：[#2543](https://github.com/zts212653/clowder-ai/issues/2543)。**已关闭（COMPLETED）**：#2546 于 2026-12-24 20:08 UTC 合入 main `6a6a6daeff`；素狸在新 main 上复验红→绿成立（评估文档 §9.12「S1c 复验」）。

**模板**：Bug / 报告问题（`.github/ISSUE_TEMPLATE/bug_report.yml`）

**标题**：`[Bug] 跨话题私聊的「静默回镜」在不支持 steer 的 ACP 适配器上既不注入也不排队，原作者收不到回复`

**操作系统、版本和架构**：macOS arm64

**Clowder AI 版本**：`clowder dev (darwin/arm64)`（main `8e06dea5fd` 自行构建）

**使用方式**：CLI

**如何复现**

前提：成员所在适配器不支持中途注入——ACP `initialize` 里既没有 `_meta.steering` 也没有 `agentCapabilities.meta.midTurnPrompts`，`internal/runtime/acp_capabilities.go:68 steerMode` 判为 `acpSteerNone`，`internal/runtime/acp.go:416` 返回 `staticRunHandle`，它的 `Steer` 恒返回 `ErrSteerUnsupported`（`internal/runtime/runner.go:125`）。复现用的是 mcode 0.8.8（经待合并的 mcode 插件接入）；核心路径与具体适配器无关。

1. 话题 TA 的成员 A 用 `peer send B --topic TB "…"` 向话题 TB 的成员 B 发起跨话题请求，然后在本回合里继续等一会儿（例如跑一个约 60 秒的只读命令）。
2. B 被唤醒（`trigger=agent channel=dm`），读完文件后**只用普通文字回复**，不调用 `peer send`，回合结束。
3. 看 A 的当前回合，以及 A 回合结束后有没有新回合。

预期：与 B 显式 `peer send` 回传一致——steer 不支持时排到 A 当前回合结束后立即处理（`queued`）。

实际：

- B 的回复被回镜进 TA：一条 `channel=dm`、`peerDirection=in` 的消息写进了 TA 的私聊折叠区，也发了 `message_created`。
- `internal/engine/execute_finalize.go:726`（跨话题分支；同话题分支 `:745` 同理）对仍在运行的 A 只调一次 `trySteerActive`，返回值丢弃；`ErrSteerUnsupported` 之后没有任何排队兜底。
- A 的当前回合收不到这条回复（适配器线级只看到一次 `session/prompt`），回合正常结束后也没有私聊回合被排进来。A 要等到别的消息再叫它，才能从历史里翻到这条回复。

对照：同一环境里 B 显式执行 `peer send A --topic TA`，走 `internal/engine/peer_dm.go:195 dispatchPeerDMTask`——steer 失败后 `enqueue`，返回 `queued`，A 回合一结束就连跑一个私聊回合处理，行为正确。

**相关日志**（INF 级 stdout，已去标识；时间为 UTC+8）

```
02:17:57.535 [engine] turn.start topic=<TB> agent=<B> trigger=agent channel=dm resume=false
02:18:06.292 [engine] turn.done  topic=<TB> agent=<B> dur=8.8s tools=3
02:19:01.997 [engine] turn.done  topic=<TA> agent=<A> dur=1m11s tools=4      # B 的回复 02:18:06 已回镜进 TA；A 的回合照常跑完，中间没有注入也没有排队
02:20:14.860 [engine] turn.start topic=<TA> agent=<A> trigger=user channel=public   # 人再发一条消息，A 才被叫到并从历史里翻到回复
```

**定位与建议**

- `mirrorQuietDMReply`（`internal/engine/execute_finalize.go:675`）里两处 `_, _ = e.trySteerActive(...)`（`:726`、`:745`）。
- 建议：`trySteerActive` 返回 `false` 且目标成员仍在运行回合中时，按 `dispatchPeerDMTask` 的做法 `enqueue` 一个「回合结束后处理」的私聊任务；沿用已有的 `dmSentTargets` 去重和 `hopDepth` 深度限制，避免两边都在私聊回合时来回触发。
- 单测：`internal/engine/peer_test.go:167 TestCrossTopicPeerDMWakesIdleAndMirrorsReplyQuietly` 用的是支持 steer 的桩，覆盖不到这条路径；可以加一个 `Steer` 返回 `ErrSteerUnsupported` 的桩的变体。

**目前的替代做法**：评审方收尾时显式 `peer send` 回传；或改用 `topic spawn --to --prompt --then`（收口走 `subtopic.return` 系统消息）。两者都要求成员记得做，而「只回文字」是最自然的收尾方式，所以这条路径很容易踩到。

---

## 草稿 2 · [Bug] ACP 成员的 ask_user 问卷走 session/request_permission，被自动选了第一项，到不了人

对应提交清单 I3。issue 号：[#2544](https://github.com/zts212653/clowder-ai/issues/2544)。

**模板**：Bug / 报告问题

**标题**：`[Bug] ACP 成员的 ask_user 问卷走 session/request_permission，被自动选了第一项，到不了人`

**操作系统 / 版本 / 使用方式**：同草稿 1。

**如何复现**

1. ACP 成员（复现用 mcode 0.8.8）在回合里调用 `ask_user`，给出三个选项，等回答。
2. 看服务端怎么回、成员接下来做了什么。

预期：问题停给人。v2 已有完整的审批面（拍板卡 `kind=decision`、收件箱、`clowder approve resolve`），人选完再把所选的 `optionId` 回给适配器。

实际：适配器把问卷当作 ACP 的 `session/request_permission` 发上来，`internal/runtime/acp_session.go:94` 一律回 `buildACPPermissionAutoApprove`（`internal/runtime/acp_options.go:614`：先找 `allow_always`，没有就取第一个 `allow_once`）。请求和应答落在同一毫秒，成员按「人选了第一项」继续执行，人完全不知道有过这个问题。

适配器发上来的请求（已去标识）：

```json
{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{
  "sessionId": "mvs_…",
  "toolCall": {"toolCallId": "ask_…", "title": "<问题>", "kind": "other", "status": "pending"},
  "options": [
    {"optionId": "questionnaire:ask_…:q1_…_opt1", "name": "<选项 1>", "kind": "allow_once"},
    {"optionId": "questionnaire:ask_…:q1_…_opt2", "name": "<选项 2>", "kind": "allow_once"},
    {"optionId": "questionnaire:ask_…:q1_…_opt3", "name": "<选项 3>", "kind": "allow_once"},
    {"optionId": "questionnaire:ask_…:q1_…_cancel", "name": "Reply in chat instead", "kind": "reject_once"}
  ]
}}
```

**相关日志**：INF 级 stdout 没有对应事件（自动应答不打日志）。

**定位与建议**

- `internal/runtime/acp_session.go:94`、`internal/runtime/acp_options.go:614 buildACPPermissionAutoApprove`（只解析了 `options[].optionId / kind`，没有看 `toolCall`）。
- 问卷和工具授权在请求上是分得开的：问卷的 `toolCall.kind` 是 `other`、`toolCallId` 以 `ask_` 开头、`optionId` 带 `questionnaire:` 前缀，选项全是 `allow_once`（外加一个「Reply in chat instead」的 `reject_once`）；工具授权才会出现 `allow_always`。
- 问卷与工具授权在请求上可区分（见上），有空间把「问卷」单独处理；怎么处理该由上游定，这里只列方向、不预设立场：
  - 方向 A（重）：问卷类请求不自动批准第一项，转成一张审批单（`kind=decision`，选项取 `options[].name`），人 resolve 后把对应 `optionId` 回给适配器；需要超时（等人期间回合占着槽位），超时回 `cancelled` 或那项 `reject_once`，并提供按适配器/成员关闭的开关。
  - 方向 B（轻）：识别出问卷类请求后自动回那项 `reject_once`（"Reply in chat instead"），让成员自然回退到文字回复——不占槽位、不等人，但「停给人选」的能力就没有了。
  - 维持现状也是一个选项（下游用提示词禁用 `ask_user` 有已知的不可靠性，见替代做法）。工具授权（`read` / `edit` / `execute`）在任何方向下都建议维持自动批准现状。

**目前的替代做法**：在成员提示词里禁用 `ask_user`，改用 `clowder ask "…" --option … --option …` 发拍板卡（实测全链路通：话题转 `needs_reply`、进收件箱、人选完回执唤醒成员）。但成员换个会话就会忘，靠提示词兜不稳。

---

## 草稿 3 · [Feature] 话题档位覆盖与模型实时档位表不兼容时，希望账面看得出「请求值 / 实际值 / 不兼容」

对应提交清单 I4。issue 号：[#2545](https://github.com/zts212653/clowder-ai/issues/2545)。

**模板**：Feature / 功能建议（`.github/ISSUE_TEMPLATE/feature_request.yml`）

**标题**：`[Feature] 话题档位覆盖与模型实时档位表不兼容时，希望账面看得出「请求值 / 实际值 / 不兼容」`

**你在什么场景遇到了什么困难？**

话题给成员设了覆盖档位（例如 `xhigh`），之后话题切到一个档位表只有 `low / high / max` 的模型。

现状是 fail-closed 的，这点很好：`internal/runtime/acp_options.go:377` 记一条 `acp.effort_unsupported` 警告（`requested=xhigh current=max`），不下发非法值；`internal/runtime/acp.go:378` 再发一条 `EventModelUpdate`，把账面档位修正成实际值。

困难在于修正之后看不出来「发生过修正」：消息和用量记录里只有实际值 `max`，`usage.effortSource` 仍然是 `topic`（`internal/engine/execute_finalize.go:480-498`），看起来像话题设置拿到了 `max`；日志里的 `requested` 值不进账面。事后排查「这一轮为什么比预期弱 / 便宜」时，日志早就滚掉了。

**希望怎样完成这件事？**

用量记录（或消息对象）带三个字段：`requestedEffort`、`appliedEffort`、一个不兼容标记。`effortMismatch` 已经是会话的内部状态（`internal/runtime/acp_options.go:207`、`acp_session.go:41`、`:246`），只是没有透传到事件和账面。桌面端可以在消息上给一句轻提示：「话题设置 `xhigh` 不被当前模型支持，实际使用 `max`」。

目前的替代做法和局限：翻服务日志找 `acp.effort_unsupported`，或在话题里手动核对模型档位表；两者都做不到事后回看。

---

## 提交顺序与注意

- 三份互不依赖。建议顺序：草稿 1（纯 bug，证据最硬）→ 草稿 2 → 草稿 3。
- 草稿 2 涉及设计取舍（等人的时候回合占槽位怎么办），措辞按「提问题 + 给选项」写，不替上游定方案。
- 发之前再核一次 main 行号：`acp_capabilities.go:68 / :79 / :84`、`acp.go:416 / :419 / :378`、`runner.go:125`、`acp_session.go:94`、`acp_options.go:207 / :377 / :614`、`peer_dm.go:195`、`execute_finalize.go:480-498 / :675 / :726 / :745`、`peer_test.go:167`。

[素狸/GLM-5.4🐾]
