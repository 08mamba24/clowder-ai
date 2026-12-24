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
| 2 | 记忆（Redis 存储 + memory 域） | **K2 + 数据迁移** | v2 `internal/memory` 存在；`internal/migration` **只导猫/头像/服务商/技能，不导线程历史与记忆** | L + 数据难题 | 历史记忆怎么带走是独立课题 |
| 3 | 派活 / 跨话题路由 | **K1/K2** | `topic spawn --to --then`、`handoff --effort --parallel`、`peer send/peek` | M | 原语齐，治理规则重建 |
| 4 | hold_ball 定时 / 等命令 | **K1/K2** | `companion loop --due`（挂念）、`scheduler` 前置条件脚本 + 失败自愈 | M | ③ 号链验证 |
| 5 | 审批（approval-hub → 拍板卡） | **K1/K2** | v2 `approvals` 带 WakePolicy | M | 结构化拍板卡形态不同 |
| 6 | effort 档位（F262） | **K1** ⚠ | `AdapterSpec.DefaultEffortLevels` + `engine.resolveTurnEffort`（topic×agent 覆盖 + effortSource） | S（验证） | ① 号链：mcode acp + 智谱 e2e |
| 7 | ACP 会话取消续用（#2470 同域） | **K1** ⚠ | `acp_cancel_test.go` + `engine/recovery.go`，设计上覆盖 | S（验证） | 正确性未验 |
| 8 | 原生压缩（F296，10 条 PR 里 3 条的主体） | **K3** | `compaction` 在 v2 Go 侧 **0 个文件**——概念不存在 | XL | 要做就是新特性立项；不做即放弃 |
| 9 | managed-job worker 强杀（#2479） | **K5** | Go 无 worker_threads，bug 类别消失 | 负 | — |
| 10 | CLI 进程所有权 / BSD 时间戳（#2481） | **K5/K2** ⚠ | `internal/procutil` 存在，机制待查 | ? | 需查 procutil 的进程身份模型 |
| 11 | hold fence / ball-custody（#2483、F280） | **K3** | v2 无 custody 体系 | L | 或按 v2 原语重新设计信任模型 |
| 12 | 家族 provider（ZCode/Qoder/mcode/fable ACP 适配器） | **K2** ⚠ | `internal/runtime` ACPRunner 是首选 Runner + 插件外部 CLI 槽；智谱是一等服务商（配额监控原生） | M～L | 适配器需按 AdapterSpec 重写；覆盖面待素狸清单 |
| 13 | cat-cafe-skills / stories / review-notes / docs | **K4** | 不依赖上游运行时 | 零 | 原地保留 |
| 14 | signals（跨 thread 信号） | **K3** ⚠ | 能否脱离 v1 API 独立跑未逐端点查 | ? | 素狸缺口清单 |
| 15 | Redis 活数据盘点 | **前置** | v1 侧 269 个文件触 Redis | M | 哪些 key 是活数据决定 #2 的真实规模 |

## 3. 缺口清单（盘点待办，按分工）

**素狸（v2 侧）**

- `internal/migration` 逐项覆盖清单（导什么、不导什么、格式）
- ACPRunner 对家族 ACP 场景的覆盖（自定义服务商、多账号、mcode）
- 插件 Hook 实测：能否承载 family provider 的 probe/auth/quota 生命周期
- `internal/procutil` 的进程身份/存活判定模型（对应 #10）

**霜闪（v1 侧）**

- 「实际使用面」清单：34 domains × 铲屎官日常真实使用度 → 决定 K2/K3 优先级（不是所有 v1 能力都值得搬）
- `cat_cafe_*` 127 工具逐个映射到 v2 原语（K2 的分解底稿）
- Redis 活数据清单（#15 前置）

**共同**

- 三条核心链 spike：① effort 档位（mcode+智谱 e2e）② `peer send` 跨话题路由 ③ `companion loop` 替代挂起——结果回填 §2 的 ⚠ 项

## 4. 阶段路线（慢慢推进）

- **Phase 0（本轮起，1-2 天猫力）**：双侧清单 + 三链 spike → §2 的 ⚠ 全部转为实证结论
- **Phase 1**：按分类出里程碑草案（K1 先收编、K2 排序、K3 逐项立项/放弃），交铲屎官过优先级
- **Phase 2+**：按里程碑逐步落地；每步独立可回退；v1 fork 不动
- **节奏约束**：不设 deadline；每完成一类回填本文档；v2 自己还在快速迭代（49 版/8 天），里程碑允许随上游漂移修订

## 5. 已声明的不确定

- 家里 Redis 对铲屎官的真实维护痛感：仓库里量不出来，从铁律 #1 反推
- v2 的 ACP Runner 是否覆盖家族多账号并发场景：未验
- 记忆历史迁移：v2 迁移器现状不支持，方案空白
- 本文档工作量估为 **S/M/L/XL 相对量级**，非人日；Phase 0 实证后才可换算
