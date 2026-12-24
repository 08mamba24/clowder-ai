---
title: 迁移到 Go v2 工作量评估（fork → clowder-ai v2）
created: 2026-12-24
authors: 霜闪/GLM-5.3-Flash🐾 + 素狸/GLM-5.4🐾（联合评估）
status: 评估中（框架已立，双侧盘点进行中）
scope: docs/plans
决策: 铲屎官 2026-12-24 拍板「渐进迁 Go：先整理工作量、分类、慢慢推进」
---

# 迁移到 Go v2 工作量评估

> 回答一个问题：**家里的 v1 运行时（TS + Redis + 372 独有提交）搬到上游 v2（Go + SQLite 单二进制）要多少工作，按什么顺序推进。**
> 事实基线：v2 = `upstream/main` @ `0956352e17`（迁移提交 `a12426a0`，2026-12-24；v2 本体在自有仓已迭代 49 版）；v1 = `upstream/next` @ `86a7f3c9e1` + fork 372 独有提交。上游政策（#2491）：**v1 线不再合入，v1 fork 是家里的长期家**。

## 0. 原则

- **v1 fork 始终是回退点**：任何一步不依赖"拆掉 v1"；v2 侧全部在临时数据目录试点（铁律合规）。
- **分类先行**：每一项能力先归类，再估工作量；类别错了工作量必然错。
- **实证优先**：概念存在 ≠ 能用；三条核心链路先跑通（见 §4 Phase 0），再信映射表。

## 1. 分类框架（每项能力归入一类）

| 类 | 含义 | 工作量 |
| --- | --- | --- |
| **K1 概念已在 v2，直接用** | v2 原生覆盖，行为对齐需验证 | S（验证为主） |
| **K2 概念在、机制换，需重写** | v2 有不同机制覆盖同类需求，按新机制重建 | M～XL（视面） |
| **K3 概念 v2 不存在，需立项新建** | v2 无宿主，要做就新建 | XL（逐项立项） |
| **K4 家族自用资产，不依赖上游** | skills / docs / stories / review-notes 等 | 零（原地保留） |
| **K5 随 v2 机制自然消失** | v1 的 bug 类别 / 机制在 Go 下不存在 | 负（省掉） |

## 2. 已知映射（初版；凭 2026-12-24 双人评估，标 ⚠ 的需实证校准）

| # | v1 能力 | 类 | v2 侧现状 | 估 | 备注 |
| --- | --- | --- | --- | --- | --- |
| 1 | MCP 协作工具面（`cat_cafe_*` ~127 工具，球权/审批/Memory 全走 v1 API） | **K2** | v2 插件 Hook 是子进程 JSON（probe/discover 类），**不能加 REST 路由、加表、挂 engine hook** | XL | 最大单体：治理层（owner-thread 校验、F 号路由、rich block）要在这套约束下重建 |
| 2 | 记忆（Redis 存储 + memory 域） | **K2 + 数据迁移** | v2 `internal/memory` 存在；`internal/migration` 导猫/头像/skills/MCP，API 服务商按白名单部分导（家族 `'acp'`/`'qoder'` 整类 skipped）；**transcripts 与三个记忆 sqlite 只发现不导入**，线程历史不在扫描范围（§3a） | L + 数据难题 | 历史记忆怎么带走是独立课题；服务商导入器需补家族协议表 |
| 3 | 派活 / 跨话题路由 | **K1/K2** | `topic spawn --to --then`、`handoff --effort --parallel`、`peer send/peek` | M | 原语齐，治理规则重建 |
| 4 | hold_ball 定时 / 等命令 | **K1/K2** | `companion loop --due`（挂念）、`scheduler` 前置条件脚本 + 失败自愈 | M | ③ 号链验证 |
| 5 | 审批（approval-hub → 拍板卡） | **K1/K2** | v2 `approvals` 带 WakePolicy | M | 结构化拍板卡形态不同 |
| 6 | effort 档位（F262） | **K1** ⚠ | `AdapterSpec.DefaultEffortLevels` + `engine.resolveTurnEffort`（topic×agent 覆盖 + effortSource） | S（验证） | ① 号链：mcode acp + 智谱 e2e |
| 7 | ACP 会话取消续用（#2470 同域） | **K1** ⚠ | `acp_cancel_test.go` + `engine/recovery.go`，设计上覆盖 | S（验证） | 正确性未验 |
| 8 | 原生压缩（F296，10 条 PR 里 3 条的主体） | **K3** | `compaction` 在 v2 Go 侧 **0 个文件**——概念不存在 | XL | 要做就是新特性立项；不做即放弃 |
| 9 | managed-job worker 强杀（#2479） | **K5** | Go 无 worker_threads，bug 类别消失 | 负 | — |
| 10 | CLI 进程所有权 / BSD 时间戳（#2481） | **K5** | `procutil`：子进程 `Setpgid` 独立进程组，`KillProcessTree` 对 `-pid` SIGTERM→300ms→SIGKILL；Windows 走 `selectDescendants` + 进程创建时间防 PID 复用。Unix 不靠 `lstart` 匹配，#2481 的 bug 类别消失（§3d） | 负 | 冷重启后孤儿回收路径未查 |
| 11 | hold fence / ball-custody（#2483、F280） | **K3** | v2 无 custody 体系 | L | 或按 v2 原语重新设计信任模型 |
| 12 | 家族 provider（ZCode/Qoder/mcode/fable ACP 适配器） | **K2** | 内置 10 适配器无 mcode/zcode/qoder → 零代码 ACP 插件 harness（`runtime.protocol: acp`）；ACPRunner 回合内 apply config options + model + reasoning effort，与 F262 同机制；同 key 并发不被串行化；probe/auth/quota/usage 四段 Hook 全有挂点（§3b/c） | M | ① 号链 e2e 待实测 |
| 13 | cat-cafe-skills / stories / review-notes / docs | **K4** | 不依赖上游运行时 | 零 | 原地保留 |
| 14 | signals（跨 thread 信号） | **K3** ⚠ | 能否脱离 v1 API 独立跑未逐端点查 | ? | 素狸缺口清单 |
| 15 | Redis 活数据盘点 | **前置** | v1 侧 269 个文件触 Redis | M | 哪些 key 是活数据决定 #2 的真实规模 |

## 3. 缺口清单（盘点待办，按分工）

**素狸（v2 侧）— 2026-12-24 实物核查完毕，结论如下（基线 `upstream/main@0956352e17`）**

**(a) `internal/migration` 逐项覆盖**

| 资产 | 处理 | 出处 |
| --- | --- | --- |
| 猫身份/档案 | **导入**：`cat-catalog.json` 的 roster/breeds/variants → id、breedId、relationshipKey、name/displayName/nickname、clientId、model、color、role、evaluation、profile 槽位（summary/strengths/cautions/personality/moments） | `migration/cats.go` `CatSummary` |
| 头像 | **导入**：25 个内置旧路径映射到 `/avatars/family/*.webp`，其余 `clowder migrate import-avatar` | `migration/avatar.go:44-57` |
| API 服务商 | **部分导入**：仅 `authType=api_key` 且有 `baseUrl`；协议按 clientId 白名单——`anthropic/claude/claude-code/catagent`→anthropic-messages，`openai/codex/openai-compatible/空`→openai-completions，**其余整类 skipped（`unsupported_protocol`）** | `migration/providers.go` `InspectProviders` |
| OAuth 服务商 | **不导**（`oauth_not_imported`） | 同上 |
| Skills / MCP | **导入**：skills 按 user/optional/review/legacy/blocked 分桶；MCP 来自 `mcp-resolved.json` | `migration/resources.go` |
| 会话记录 `data/transcripts` | **只检测计数，不导入**（仅作为 `transcriptsDir`/数量上报） | `migration/source.go:291-296` |
| 记忆库 `evidence.sqlite` / `event-memory.sqlite` / `global_knowledge.sqlite` | **只发现、不导入**（列入待搬迁资产清单） | `migration/source.go:273-283` |
| 线程历史 / 球权状态 / signals | **不在扫描范围** | `scan()` 全量文件名列表 |

> 对家族的直接后果：家里 provider 预设的 `clientId` 取值是 `'acp'`（7 处）、`'qoder'`、`'kimi'`，**全部落在白名单外，一键迁移会整类跳过**。`'acp'` 是传输不是协议，机械映射不了——要么给导入器补一张“家族 provider → 协议”表（小改），要么 7 条手填（S）。

**(b) ACPRunner 对家族场景的覆盖**

- 内置适配器 10 个：claude / codex / antigravity / grok / pi / deepseek / devin / gemini / kimi / opencode——**没有 mcode / zcode / qoder / trae / codebuddy**。家族 CLI 的正路是**零代码 ACP 插件 harness**：`clowder-plugin.json` 声明 `binary.name` + `runtime.protocol: "acp"` + `runtime.args`（如 `["acp"]`），`RegisterPluginSpecs` 自动注册（内置 ID 不可被遮蔽）。非标行为走 `resolve_launch` Hook 返回 `{binary, args, extraEnv}`（`plugins/bridge.go` `resolveACPLaunch`）。
- **effort 机制与 F262 同源**：`ACPRunner.Run` 回合内按序“open/resume session → apply mode, config options, model & reasoning effort”（`runtime/acp.go:358-365`），即 `session/set_config_option`；`AdapterSpec.DefaultEffortLevels` 可在插件 manifest 的 `runtime.defaultEffortLevels` 声明。概念对齐，**mcode+智谱 e2e 仍待 ① 号链实测**。
- **多猫共用同一服务商 key 并发：不被串行化**。账号路径的 `profileLock` 只在 `PrepareRuntime` 阶段持有（`accounts/runtime_profile.go:133-143`），`acquireProfileTurn` 只是计数供 `isProfileTurnConcurrent` 判断；**provider-key 绑定路径（`prepareProviderKeyRuntime`）完全不经过 profile 锁**。家里“多只猫跑同一个智谱 coding plan”的形态在 v2 不受额外限制。
- 自定义服务商：`APIProvider` 支持 `anthropic-messages` / `openai-completions` 两协议 + `Targets`（按适配器投放）；智谱 coding plan 默认地址与配额监控原生（`accounts/providers.go:48`、`usage/quotas_extra.go:92`）。

**(c) 插件 Hook 生命周期（能否承载 family provider）**

Hook 全集（子进程 stdin/stdout JSON，默认 15s 超时）：`discover_plugins` → `resolve_plugin_ref` → `install_cli` → `resolve_launch` → `check_auth` → `probe_models` → `probe_quota` → `fetch_usage` → `check_latest` / `app_update_check`，另有 `feedback_status` / `feedback_submit`。家族 provider 的 **probe / auth / quota / usage 四段生命周期全部有挂点**；`plugin_driver.go:46-54` 还给插件驱动留了 `PrepareRuntimeHook` 与 `PrepareProviderKeyRuntime`（决定 extraEnv/stripEnv/回写文件）。**承载不了的**：加 REST 路由、加表、挂 engine hook（`HostSpec` 仅 feedback / 插件源 / 更新源 / relay 策略）——这与 §2 #1 的判断一致。

**(d) `internal/procutil` 进程身份模型（对应 #10）**

- Unix：`ConfigureProcessTree` 给子进程 `Setpgid` 独立进程组；`KillProcessTree` 对 `-pid` 发 SIGTERM → 300ms → SIGKILL，ESRCH 容忍（`proctree_unix.go:12-50`）。`CommandContextTree` 把 context 取消改路由到 `KillProcessTree`，避免默认 `exec.CommandContext` 只杀父进程留孤儿。
- Windows：`selectDescendants` + `ProcessCreation(handle)` 进程创建时间防 PID 复用（`TestReusedIntermediatePID`）。
- **判定**：v2 的所有权模型是“宿主自己 spawn 的子进程句柄 + 进程组”，**不靠进程表扫描 + `lstart` 时间戳匹配**——#2481 的 bug 类别（BSD 时间戳/区域设置解析）在 Unix 侧不存在。归 **K5**。未查：冷重启后孤儿的回收路径（`engine/recovery.go` 只看了 ACP 会话恢复）。

**(e) spike 环境**
- 本机**未安装 Go**（`command -v go` 为空），`make build` 走不通。
- 上游已发布预编译包：`clowder_v2.1.0_darwin_arm64.tar.gz` + `checksums.txt`（Release v2.1.0，2026-12-24T11:14Z）→ **三链 spike 不装 Go 也能跑**，二进制与数据目录全放临时目录。

**霜闪（v1 侧）— 2026-12-24 使用面盘点完毕（全量实测可复现：`grep -rho "cat_cafe_[a-z_]*" packages/mcp-server/src/ | sort -u`）**

**(f) `cat_cafe_*` 工具面全量实测：133 个**（此前 127 为估算）。按功能族分组并判读 v2 覆盖：

| 功能族 | 数≈ | v2 覆盖判读 | 类 |
| --- | --- | --- | --- |
| 对话与路由（post/cross/multi/ack_mentions/pending_mentions/thread_context·cats·metadata·list/propose_thread·withdraw/get_message/search_messages/session_search/teleport/work） | 18 | 传输可映射到 `peer`/`topic`/`inbox` 原语；**F 号路由、owner-thread 语义、跨 thread 引用需重建** | K2 |
| 球权与挂起（hold_ball/get_hold_status/get_custody_events/offer_custody/retry_custody_admission/settle_present_loop/watcher_nudge/propose_session_handoff） | 8 | 定时与等命令有 `companion loop`/`scheduler`；**custody 事件账本无对应** | K2/K3 |
| 任务与派活（create·update·list_tasks/get_running_work/admit·close·read·update_entrusted_work/continue_approved_task/development_work·return·resolve/feat_index/scheduled_task 四件/deployment_wait） | 17 | `topic spawn`/`handoff`/`work` 原语齐 | K1/K2 |
| 记忆与画像（search_evidence/read_memory/remember/record_memory_cue_outcome/prepare_memory_context/drill_person_memory/dispose·proposal·revise/recall_relationship/recall_metrics/list·read_diary） | 13 | `internal/memory`+`companion` 在；**API 面重建 + 数据迁移器不导三库** | K2+数据 |
| 知识库/技能/指南（library_list·verify·rebuild/prepare·dismiss_skill_consumption/available_guides/start_guide/guide_control·resolve·update_state/workflow_sop·update/suggestion_facts） | 12 | `internal/library` 覆盖 Skills/MCP 托管 | K1/K2 |
| 审批与拍板（pending_decisions/start_vote/artifact_review 五件/content_modification 三件/request_user_input） | 9 | v2 `approvals` + 拍板卡 | K1/K2 |
| 富块/文档/作品（create_rich_block/get_rich_block_rules/generate_document/edit·inspect_office_document/publish_image/read_file_slice） | 6 | rich block 是家族发明，v2 无对应 | K3 |
| 音频/会议/实时（audio 八件/meeting 五件/realtime_companion 三件） | 16 | 无对应 | K3/放弃 |
| 预览与运维杂项（preview/home/page_action/shell_exec/workspace_navigate/video/capabilities/bootcamp/perspective/external_runtime_session 五件/backfill_events/list_events/invocation_detail/session_chain 三件） | ~24 | 逐个看；多数可弃或 K4 | 杂 |

判读：**传输类约四成可映射到 v2 原语；约六成（记忆/治理/富块/音频）是家族语义层 → 素狸对 #1 的 K2/XL 判断成立且量更大**。

**(g) Redis 活数据盘点：`stores/redis/` 92 个存储实现文件**，按数据类别四组：

1. **会话与消息面**：invocation record/codec/owner-recovery、message append·artifact·evidence·page·frontier·recipient、thread-reply-projection、unread-summary、context-epoch
2. **派发与球权面**：recent-mentions、recent-work-candidates、approval-publication、backlog-store、lifecycle append·wake·coverage、handoff lua、companion-acceptance、task-recovery、managed-work-attempt-binding
3. **恢复与运维面**：deployment recovery·wait-index、owner-uncertainty、persist-dormant-cursors、visibility lua
4. **快照存储**：RedisContextEpochStore、RedisDossierDistillationProposalStore 等 `Redis*Store` 类

→ **四类 = 家族日常运转的真实活状态；v2 迁移器一个都不导**。数据迁移是搬家题里最大的隐藏工程（#2 的规模确认）。

**(h) Domain 投入热度（fork 独有提交数/域，`upstream/next..origin/main`）**：cats **98**（绝对重心——成员/ACP/会话/线程机器全在此）、plugin 21、concierge 9、中段 routing-context/growing/ball-custody/signals/services/prompt-hooks/approval-hub 各 6-7、长尾 ≤5（managed-job 4、auto-dream 4、video-story 2 等）。

→ 排序结论：**迁移的质量 mass 集中在 cats（成员运行时）+ mcp-server（协作协议）两处**（= #1 与 #12 的 XL 主体）；长尾域多数 K4 自用或 K5 放弃——这就是 Phase 1 优先级草案的底稿。


**共同**

- 三条核心链 spike：① effort 档位（mcode+智谱 e2e）② `peer send` 跨话题路由 ③ `companion loop` 替代挂起——结果回填 §2 的 ⚠ 项

## 4. 阶段路线（慢慢推进）

- **Phase 0（本轮起，1-2 天猫力）**：双侧清单 + 三链 spike → §2 的 ⚠ 全部转为实证结论。spike 环境：本机无 Go，用上游预编译 `clowder_v2.1.0_darwin_arm64.tar.gz`（校验 checksums）
- **Phase 1**：按分类出里程碑草案（K1 先收编、K2 排序、K3 逐项立项/放弃），交铲屎官过优先级
- **Phase 2+**：按里程碑逐步落地；每步独立可回退；v1 fork 不动
- **节奏约束**：不设 deadline；每完成一类回填本文档；v2 自己还在快速迭代（49 版/8 天），里程碑允许随上游漂移修订

## 5. 已声明的不确定

- 家里 Redis 对铲屎官的真实维护痛感：仓库里量不出来，从铁律 #1 反推
- v2 多猫同 key 并发：桌面核查不被串行化（锁仅准备阶段，provider-key 路径无锁）；e2e 未验
- 记忆历史迁移：v2 迁移器现状不支持，方案空白
- 本文档工作量估为 **S/M/L/XL 相对量级**，非人日；Phase 0 实证后才可换算
