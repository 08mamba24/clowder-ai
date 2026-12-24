---
title: 上提 upstream 清单（fork → zts212653/clowder-ai）
created: 2026-12-24
author: 翠环/MiniMax-M3.1-Flash🐾
status: 持续更新
scope: docs/plans
---

# 上提 upstream 清单（2026-12-24）

> 这份清单回答一个问题：**origin（家里的工作 fork）里哪些东西值得向 upstream（公开上游）提 PR，分别怎么提。**
> 判定基线：`upstream/next` @ `86a7f3c9e1`。

## 0. 结论摘要

- fork 相对上游的差异是 **411 个提交 / 894 个文件**，但**真正可上游的是少数**：绝大多数是「家族自建 provider」「家族内部流程」「家族文档产物」，上游没有对应宿主，提上去等于要求上游接纳整套家族架构。
- 本轮已提 **10 个 PR + 11 个 issue**：翠环 4 条 `#2470`（ACP 取消恢复，issue `#2469`）、`#2472`（thread effort 覆盖，issue `#2471`）、`#2474`（mcode 原生压缩 provider，issue `#2473`）、`#2476`（codex 6.1/6.2 档位，issue `#2475`）；霜闪 6 条 `#2479`/`#2481`/`#2483`/`#2485`/`#2487`/`#2489`；另有只提 issue 的 `#2477`（codex MCP 配置表）。
- **mcode（MiniMax Code）接入**共拆 4 个 PR：M1 已提（`#2474`），M2/M3/M4 排在其后，详见 §3.1。
- 有 1 条 bug（codex MCP 配置表）**只能提 issue、不能提 PR**：修复代码在 fork 自建的捆绑归档 tgz 里，上游需要自己重建归档。
- 上游历史上对家里 PR 的接受信号很清晰：**通用基础设施修复被合并，成员/provider 专属改动被关闭**。这是下面所有取舍的基准。
- **第二批（霜闪/GLM-5.3-Flash，2026-12-24 下午）**：§3.1 M2/M3/M4 + §3.2 的 4/5/6 已全部提交——PR `#2481`/`#2479`/`#2483`/`#2485`/`#2487`/`#2489`，issue `#2478`/`#2480`/`#2482`/`#2484`/`#2486`/`#2488`。M2/M3/M4 为叠加分支（base `next`，分支内含 M1 提交，M1 合入后逐层 rebase 去重）。
- **CI 终态（2026-12-24 10:30 UTC）**：10 条 PR 里 **8 条全绿**（`#2470`/`#2474`/`#2476`/`#2479`/`#2481`/`#2485`/`#2487`/`#2489`——`#2489` 的 Lint 与 Windows 随 Biome 修复一并转绿）；只剩 `#2472` 与 `#2483` 各一个 `Test (Windows)` 失败——**两个都是上游既有集成用例在 runner 网络抖动下的超时，与本 diff 无 import 图交集**，已各带证据在 PR 里请维护者重跑（我们在上游无 admin 权限，无法自行重跑）。
- **上游 2026-12-24 08:54 UTC 把 `main` 迁到 v2（Go + SQLite + React 19），v1 归档到 `legacy/v1` / `legacy/v1-next` / tag `v1-final`**——但 **`next` 原封未动**（仍是 `86a7f3c9e1`），我们 10 条 PR 的 base 与 diff 依旧成立。详见 §6。

## 1. 判定基线（先对齐，再谈判）

| 项 | 事实 | 影响 |
| --- | --- | --- |
| remotes | `origin` = 08mamba24/clowder-ai（工作 fork）；`upstream` = zts212653/clowder-ai（公开上游） | PR 头在 fork，base 在上游 |
| 上游双线 | `next` @ `86a7f3c9e1`（活动集成分支，领先 main 264 个提交）；`main` @ `e6478174c0`（稳定线，另有 7 个 main 专属提交） | 普通 PR 一律以 **next** 为目标 |
| 分支要求 | CONTRIBUTING：从上游最新 `next` 开分支，提交前核对 base | 每个 PR 都是「upstream/next + 少量补丁」 |
| F 编号 | **全项目共享**，上游已有 F262（thread effort）、F296（continuity） | mcode 压缩挂在既有 F296 下，**不需要新 F 号** |
| Bug 追踪 | Bug 不分配 F 号，直接用 GitHub Issue 号 | 每个 bug 先开 issue，PR 里 `Fixes #N` |
| 差异规模 | `git log upstream/next..origin/main` = 411 提交；`git cherry` 判定其中 372 个是 fork 独有补丁（其余为合并提交） | 分类按 372 个补丁做 |
| 上游底座 | 只有**通用 ACP + 插件 agent-adapter 契约**（`requestNativeCompaction`、`declared-native-controls`、`/compact-native` 路由、PDL 调用点） | fork 的 provider 专属代码大多没有上游宿主 |
| 上游**没有**的东西 | 没有 Codex / Qoder / ZCode 内置 provider；没有 `plugins/` 顶层目录；没有任何 mcode 代码；没有 `review-notes/` 下的 mcode 记录 | 这些不是「上游缺口」，而是「要不要把家族架构也上游」 |

### 上游接受信号（08mamba24 历史 PR）

| 被合并 | 被关闭 |
| --- | --- |
| #1494 mcp 严格只读、#1493 证据正则、#677/#657 WSL 超时与开发机隔离、#352 E2BIG、#437 线程索引自愈、#529 per-slot cancel、#590 空 thinking signature 救援、#202 Redis key 前缀 | #2464 模型家族分组 @全体{family}猫、#1516 F247 workspace agent、#1447 DSH/zai MCP、#1472/#1467 Qoder、#1461 DSH 绑定、#307 provider-aware effort normalization |

规律：**与成员/provider/家族拓扑无关的通用可靠性修复 → 容易被接受；绑定家族拓扑的改动 → 被关闭。**

## 2. 分类结论

- **A 类｜可直接上游**（上游是真缺口，改动自洽）：本轮已提 2 个，剩余见 §3。
- **B 类｜需移植改造**（上游是缺口，但 fork 形态与上游架构已分叉）：需手工重写，不能 cherry-pick。
- **C 类｜家族内部**（上游无宿主 / 属于家族拓扑）：明确不提交。
- **D 类｜已在上游或已提过**：去重，避免重复劳动。

## 3. 上提清单

### 3.1 mcode（MiniMax Code）接入 —— 4 个 PR

上游已有通用压缩契约与路由，**只缺 MiniMax Code 的 provider 实现**。原始提交 `9f9cd5dc6f` 基于 fork 已不存在的 `AcpAgentService`/`AcpProcessPool`，**不能直接 cherry-pick**；仓库内已有一份移植到上游现行成员服务的候选（`integration/upstream-next-origin-856e5bcf`），以它为源。

| PR | 标题 | 内容 | 状态 |
| --- | --- | --- | --- |
| M1 | feat(mcode): native context compaction for MiniMax Code members | 新增 `providers/acp/mcode-native-compaction.ts`（`isMcodeAcpLaunch` + `createMcodeNativeCompaction`）；在 `configured-acp-member.ts` 上挂 3 行 hook；`acp-stdio-leases.ts` 增加 currentness 门控（陈旧成员在触达 ACP 线前被拒）；4 个新回归 + wire fixture | ✅ 已提 PR `#2474`（issue `#2473`）：8 文件 +1006/-5，31/31 回归全绿 |
| M2 | feat(mcode): compaction route and PDL entry wiring | `native-session-control-routes.ts`：capabilities 端点、`workingDirectory` 贯通、`not_needed` 分支、`contextUsage` 落库、并发闸；`services/types.ts` 增 compaction observation 字段；PDL 成员行「压缩上下文」入口 | ✅ 已提 PR `#2485`（issue `#2484`）：16 文件 +779/-15，红 API 10 败 + web 5 败 → 绿 19/19 + 11/11 |
| M3 | fix(mcode): compact in the turn's working directory / raise the client timeout | `d327326cd2`（在回合实际目录压缩）+ `fix/native-compaction-request-timeout`（客户端传输超时 30s → 170s，压过服务端两段预算 150s，低于代理 190s） | ✅ 已提 PR `#2487`（issue `#2486`）：2 提交 +245/-25，红 4+1 败 → 绿 25/25 + 12/12 |
| M4 | feat(F262): let MiniMax Code members take thread effort tiers | `packages/shared/src/cli-effort.ts` 增 `AcpClientLaunch`/mcode 档位；新增 host-effort-write（改放 `session-contract/`，见 §4.5）；ThreadStore effort sidecar；ACP 载体写入档位 | ✅ 已提 PR `#2489`（issue `#2488`）：8 提交（5 个 fork 原提交保留素狸署名 + 1 个上游适配 + 1 个架构重塑 + 1 个 Biome 门禁修复），红 2+13+套件级 → 绿 202/202 + 20/20 + 35/35；重塑后 shared 里 client 字面量 0 处、守卫 PASS |

M1/M2 需要一个上游侧成员样例配置：mcode 成员定义在运行时 catalog（`cat-cafe-runtime/.cat-cafe/cat-catalog.json`），**未入库**，上游 PR 需说明识别方式是「按启动命令识别」而非「按成员 id」。

### 3.2 通用 bug 修复（按上游价值排序）

| # | 类型 | 标题 | 来源 | 上游缺口证据 | 移植方式 | Issue | PR | 状态 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | bug | fix(acp): resume a cancelled session by id instead of rebuilding it | `bf09191564` | 上游 `/compact-native` 与 ACP 租约无「显式取消」原因载体；打断后每轮新建会话 | **cherry-pick 零冲突**；7 文件 +342/-7 | `#2469` | `#2470` | ✅ 已提：cherry-pick 零冲突，红 11 例 4 过/7 败 → 绿 65/65；CI 21/21 全绿（Windows 重跑转绿） |
| 2 | bug | fix(api): scope thread effort controls to local execution | `9ca54583f37` | 上游 `buildEffortRow` 只看 clientId+模型，云端成员被投影出无效控件 | 源码干净落地；测试按上游目录结构重写（+46） | `#2471` | `#2472` | ✅ 已提：红 16 例 8 过/8 败 → 绿 16/16；CI 20/21，唯一红是上游既有 Windows 集成用例超时（非本 diff），已带证据请维护者重跑 |
| 3 | bug | fix(codex): recognize GPT-6.1/6.2 Ultra and Fast capabilities | `05890bef48` + `ffac5ffe3f` | 上游 `supportsCodexFastModel` 只认 `^gpt-5\.(4\|5\|6)`；`OPENAI_MAX_ULTRA_MODELS` 缺 6.1/6.2 | 手工改快照常量 + 移植用例（4 文件 +82/-1） | `#2475` | `#2476` | ✅ 已提：基线 17 失败 → 57/57 全绿；CI 20/20 全绿 |
| 4 | bug | fix(runtime): recognize known legacy BSD process timestamps | `c96a6bcd3a` | 上游 `sameUnixProcess` 只有逐字节比对，无 `sameChineseBsdProcessStart` | 源码干净，测试文件 1 处冲突 | `#2480` | `#2481` | ✅ 已提：源码干净 + 测试按上游布局重写，红 1 败 → 绿 4/4（含真实 macOS `ps` e2e）；CI 21/21 全绿 |
| 5 | bug | fix(managed-job): let reconciliation workers release native resources | `bdffcfc266` | 上游仍在 `message` 回调里 `void worker.terminate()`，SQLite worker 拆卸期崩溃 | **cherry-pick 零冲突**（1 文件 3 行） | `#2478` | `#2479` | ✅ 已提：3 行修复 + 40 行行为回归（包装 `Worker.prototype.terminate` 计数），红 → 绿 1/1；CI 21/21 全绿 |
| 6 | bug | fix(api): hold owner fence must accept cross-cat @ handoffs | `1b100c1257` | 上游 `callback-hold-ball-routes.ts:445` 仍用 `targetCats.includes(record.catId)` 把子 hop 与父 hop 比较 | 手工改一行 + 带上游版回归 | `#2482` | `#2483` | ✅ 已提：删 `target_cat_missing` 谓词 + 跨猫准入用例，红 503 → 绿 route 6/6 + seam 11/11；仅剩一个上游既有 Windows 集成用例超时 |
| 7 | bug（安全） | make ref-keyed account/credential stores prototype-safe | 9 个提交（`1ae90ec909` 等） | 上游 `catalog-accounts.ts` 仍用普通 `{}` + `ref in global`，`__proto__`/`toString` ref 会静默丢号并伪造内建身份 | 需新增 `ref-store.ts`，9 个提交作为一个系列 | — | — | 待做（风险最高，建议先与上游 maintainer 对齐口径） |
| 8 | bug | refuse to start the runtime from the disposable runtime checkout | `644903b0ed` | 上游 `scripts/runtime-worktree.sh` 无 `ensure_runtime_workspace_boundary` | 需适配上游脚本 | — | — | 待做 |
| 9 | feature | model-family group mentions（@全体{family}猫） | `6d4275eeae` + `aa67d77f82` + `69f04e536f` | 上游 `AgentRouter.ts` 仍是内联 `collectBreedGroups()`；`cat-display-name.ts` 无 `collectModelFamilyMentionForms` | 需重切（上次 `#2464` 携带 90+ 无关提交被关闭） | — | — | 暂缓：**#2464 已被关闭**，重提前需先与上游确认口径 |

### 3.3 只提 issue、不提 PR

| # | 标题 | 原因 | 状态 |
| --- | --- | --- | --- |
| I1 | codex CLI 会拆分带引号的 dotted `--config` 路径，MCP server 应以整表传入 | 修复代码在 fork 自建的 `official.agent-codex/0.2.0-alpha.14.1` 归档内，上游发的是 `0.2.0-alpha.14`；仓库源码无法表达该修复，上游需自行重建归档 | ✅ 已提 issue `#2477` |
| I2 | [Bug] 跨话题私聊「静默回镜」在不支持 steer 的 ACP 适配器上既不注入也不排队，原作者收不到回复 | 修复点在 `engine/execute_finalize.go` 的收尾路径，排队语义与防乒乓边界要先和上游对齐；先用 issue 报告 | ✅ 已提 issue `#2543`，上游 #2546 已修复合入并关闭，素狸复验通过（草稿：`2026-12-24-upstream-issue-drafts.md` 草稿 1） |
| I3 | [Bug] ACP 成员的 ask_user 问卷走 `session/request_permission`，被自动选第一项，到不了人 | 涉及「问卷 vs 工具授权」的区分口径与转审批面的设计取舍 | ✅ 已提 issue `#2544`，上游已确认、待作者评估（草稿 2） |
| I4 | [Feature] 话题档位覆盖与模型档位表不兼容时，账面带上请求值 / 实际值 / 不兼容标记 | 现状已 fail-closed，只是不可见；小改进，看上游意愿 | ✅ 已提 issue `#2545`，上游已确认、待作者评估（草稿 3） |

## 4. 明确不上提的（及原因）

- **家族自建 provider**：ZCode / Qoder / DSH ACP 适配器、`CodexAgentService`、`QoderAgentService`、`agy-native` 工具层——上游没有这些宿主，提上去等于要求上游接纳整套家族 provider 架构。
- **家族特性域**：`ball-custody`、`concierge`、`growing`、`auto-dream`、`signals`、`story` 等 F2xx/F3xx 专属行为（例外：`3e6c3a1346` 是通用加载器 bug，但它落在 `growing` 域，是否提交取决于上游是否接受该域的修复）。
- **家族拓扑绑定**：模型家族分组 @全体{family}猫（上游已关一次）、F247 cloud cat family、F317 Qoder onboarding 全套（49 个提交）。
- **fork 自建捆绑归档**：`official.agent-agy 0.2.0-alpha.13.local.N`、`official.agent-codex 0.2.0-alpha.14.1`——修复在归档内，上游发自己的版本号。
- **fork 专属 web 面**：成员配额刷新（`packages/web/src/components/members/*` 在上游不存在，上游成员 UI 在 `components/settings/members/`，形状不同）。
- **家族文档产物**：`docs/stories`、`docs/cat-names`、`review-notes/**`、`assets/avatars/**`、`HANDOFF.md`、启动脚本与 worktree 工具。
- **已被上游覆盖**：CI `fetch-depth: 0`（上游 `ci.yml` 已有）、`archive-clone.py` Py3.9 兼容、Hub 编辑器空 startupArgs、merge-gate `--repo` pin（上游实现更严）。

## 4.5 上游 CI 的两道硬门槛（下一轮动手前先看这里）

上游 `pnpm check` 有两道守卫会直接决定 PR 能不能进 CI 绿灯，本轮各踩了一次：

- **Directory Size Guard（ADR-010 棘轮）**：以 `packages/api/src` 为根统计每个目录的 `.ts` 文件数（`index.ts` / `.d.ts` 不计），基线取与 `upstream/next` 的 merge-base。**已达 25 个文件的目录不得再增文件**——哪怕只多 1 个也会红。实测 `agents/invocation/` 基线 140 个文件，#2470 新增 `abort-reason.ts` 直接 CI 红。处理方式：把新文件放到唯一消费方所在的 `agents/session-contract/`（17→18，仍在阈值内），内容不变、import 改为同目录相对路径。**动手前先数目标目录的文件数。**
- **check:capability-tips**：改动 `docs/features/*.md` 且该文档带 `tips_exempt` 时，豁免文本必须**显式续期**（不能与基线逐字相同），否则报 "unchanged tips_exempt cannot cover a new contribution-relevant change"。#2474 因此续期了 F296 的 `tips_exempt`（说明本次只落 provider、成员行的压缩入口随路由 PR 到，故不新增 F296 用户动作）。**改任何带豁免的 feature 文档前先看它的 frontmatter。**

第二批补三条：
- **fork 系列往演进过的上游 cherry-pick，先量三方分歧**：上游 ThreadStore/RedisThreadStore 与 fork 系列起点零分歧时整段干净套用；但 thread-member-effort 被 #2472 重构成 GET/PATCH 两处校验，fork 的单点能力判定必须拆成共享 helper 落到**两处**（漏一处 = 名册绿、写入仍 400，被本方回归当场抓住）。
- **干净合并的 hunk 会夹带未合并 PR 的 import**：fork 上下文行里的 `abort-reason` import（来自未合并的 #2470）被自动合并带进来且无使用点——逐文件核对新增 import 的模块在上游是否真实存在。
- **新文件落位前数目录**：`host-effort-write.ts` 按唯一消费方改放 `session-contract/`（17 → 18；#2470 合入后 19，仍低于 25）。

第三批（2026-12-24 上午 CI 归因）补四条：
- **Biome 门禁是全仓扫，不是只看改动文件**：上游 Lint job 跑 `pnpm biome check . --diagnostic-level=error`（实测扫 11418 个文件）。CI 只拦 error 级，warning/info 级不拦——所以「本地 `biome check` 干净」不等于 CI 干净，**必须用 CI 的原命令原参数在仓库根复跑**。#2489 的 Lint 红就是两个文件：`RedisThreadStore.ts` 的 format + `mcode-effort-override.test.ts` 的 organizeImports。
- **`biome check --write` 会连 warning 级诊断一起修，必须限定文件**：整仓跑 `--write` 时它顺手改了 7 个无关文件，其中 `packages/api/src/config/win32-fs-security.ts` 把 PowerShell 字符串里的 `Microsoft.PowerShell.LocalAccounts\Get-LocalGroup` 反斜杠吃掉（会破坏 Windows SID 查询）。**规矩：Biome 修复只对改动文件跑，且逐行看 diff。**
- **上游 Windows 集成用例 flaky 的归因四件套**：`Test (Windows)` 的车道跑的是**固定文件集**（与本 diff 无关）；同一用例在同日姊妹 PR 的同车道通过；本 diff 文件与失败文件**无 import 图交集**；基线 `86a7f3c9e1` 自身 CI 绿。四条齐了才判「runner/网络侧」，再请维护者重跑——**我们没有上游 admin 权限**，`gh run rerun` 会被 403 拒绝。
- **上游 catalog 拉取失败会挤掉集成用例的时间预算**：`loadMachinePluginCatalog` 用 `AbortSignal.timeout(DEFAULT_CATALOG_TIMEOUT_MS)`（上游 `next` 里是 **5s**）做有界传输，失败后才回落打包好的目录——**回落是 fail-open 的，但要等满这个超时**。runner 拉不到 `raw.githubusercontent.com` 时，setup 先等满 5s 再继续，setup 累计吃掉约 25s，随后那个用例只剩十几秒，撞上自身 40s 的 abort。这是上游 CI 的韧性缺口，已在 PR 评论里写明根因。
- **别把日志时间差当成阻塞时长**：本案最初把「用例开始到报错日志」当成 catalog 拉取阻塞，读了源码才发现真正的超时上限是 5s——**量阻塞必须读常量与调用链，不能只对齐时间戳**。




第四批（CI 跟踪轮）补两条：
- **本地验证必须跑 CI 的同一命令原参数**：上游 Lint 的 Biome 是全仓 `biome check . --diagnostic-level=error`（11418 文件），只对改动文件局部复跑会漏掉其他文件的红（本轮 RedisThreadStore 的 format 与测试文件的 import 排序就是这么漏的，被翠环全仓复现抓住）。
- **`biome check . --write` 连 warning 级一起修**：整仓自动修会破坏无关文件（本轮 PowerShell 字符串反斜杠被吃掉）。规矩：Biome 修复只对 CI 点名的文件跑，且逐行看 diff。

另有一条流程教训：**改动提交内容后必须验远端分支的真实内容**，不能只看工作区。#2470 在 `--amend` 时漏带 import 改写，工作区编译与 65/65 回归全绿，但推上去的那一版 import 仍指向旧路径（会编译失败）。复核方式：

```bash
gh api "repos/08mamba24/clowder-ai/contents/<path>?ref=<branch>" --jq '.content' | base64 -d
```

## 5. 后续里程碑

1. **M1 已提**（`#2474`，分支 `feat/mcode-native-compaction-next`，base `next`）：8 文件 +1006/-5，回归 31/31，CI 21/21 全绿。
   （翠环另已提 `#2470`/`#2472`/`#2476` 与 issue `#2469`/`#2471`/`#2473`/`#2475`/`#2477`，均 base `next`。）
2. **M2/M3/M4 已提**（`#2485`/`#2487`/`#2489`）：M2 落地了暂缓的两个路由集成回归；M2/M3/M4 为叠加分支，base `next` 且分支内含前序提交，前序合入后需逐层 rebase 去重。#2489 已按架构 review 重塑（client 分支下沉为 adapter 声明）并修掉 Biome 门禁。
3. **§3.2 的 3–6 号已全部提交**（`#2476`/`#2481`/`#2479`/`#2483`）。
4. **CI 收口待上游重跑**：10 条里 **8 条全绿**；`#2472` 与 `#2483` 各剩一个 `Test (Windows)` 用例超时（上游既有集成用例，与 diff 无交集），已在 PR 里带证据请维护者重跑；我们在上游无 admin 权限，无法自行 `gh run rerun`。
5. **§3.2 第 7 号（原型污染加固）**先与上游 maintainer 对齐口径再动手。
6. **§3.3 I1** 提 issue，把「整表传入 MCP server」的技术细节交回上游维护者。

**退出条件**：当 §3.1 的四个 PR 与 §3.2 的 1–6 号全部提交完毕、CI 绿灯（重跑后，当前 8/10 已绿），且 §3.2 的第 7/8/9 号明确「提交 / 暂缓 / 不做」的结论被上游确认，本轮上提收口。

## 6. 上游 v2 迁移：判定基线的外部变量

上游 ops 在我们的 PR（`#2476`/`#2481`/`#2485`/`#2487`）与 issue 上批量公告：**`main` 已切到 v2（Go + SQLite + React 19 单二进制）**，v1 代码与历史分支归档到 `legacy/v1`、`legacy/v1-next`、tag `v1-final`；并要求「如需继续基于新版贡献，请拉取最新 `main` 重新提交 PR」。插件仓 `zts212653/clowder-ai-plugins` 已改名为 `zts212653/cat-cafe-plugins`，**旧名被 v2 轻量插件的新仓复用**。

本猫逐项核实（`git ls-remote upstream` + GitHub API）：

| 事实 | 证据 |
| --- | --- |
| `main` 已迁移到 v2 | `main` → `a12426a0aa08`（2026-12-24 08:54 UTC）`chore: migrate main to clowder-ai v2 (Go + SQLite + React 19) (#2468)` |
| **`next` 没有迁移** | `next` → 仍是 `86a7f3c9e1`（2026-12-21），与本清单的判定基线逐字一致 |
| v1 线完整归档 | `legacy/v1` → `e6478174c0`（旧 main 顶点）、`legacy/v1-next` → `86a7f3c9e1`、tag `v1-final` → `9913c482e0` |
| 我们的 PR 未被批量处置 | 10 条全部仍 OPEN；公告是**群发**（4 条 PR 上挂着同一条 ops comment），不是针对我们的单独通知 |

**含义**：这 10 条 PR 的 base（`next`）**仍然存在且原封未动**，diff 依旧零 rebase 成本地套用；但上游的**产品方向**已转向 v2，而 v2 是 Go 重写——TypeScript 补丁无法机械移植。它们的归宿（并入 legacy 线 / 全关 / 继续收）由上游维护者决定；我们这一侧只保留「证据齐全、随时可重提」的资产。**方向题（静置 / 主动收线 / 按 v2 重立项）已带 Decision Packet 交铲屎官拍板**，本清单不预设结论。

**公告全文里那条我们之前没读到的政策**（总公告 issue #2491，whutzefengxie-ops，09:17 UTC，逐字核实）：

- 「存量 open Issue 仅打标 `legacy-v1`，**不批量硬关**」
- 「**存量 open PR 不会合入旧 v1 线**；如仍想贡献，请基于最新 `main` 重新提交 PR」

现场核实：我们的 **11 个 issue 已全部被打上 `legacy-v1`**；10 个 PR 仍是 OPEN、**一个标签都没有**（与「不合入」一致）。另外 `next` 分支最后一次 CI 是 **2026-12-21**（`86a7f3c9e1`），迁移后没有新 run——v1 线已冻结（但我们 PR 触发的 CI 今天仍能完整跑完）。

**由此修正方向题的前提**：v1 线的「处置姿态」不是待明朗，而是**已经明说不合入**。真实选项不再是「等它被合」，而是「留作公开记录 / 主动收口 / 按 v2 重立项」；该题已带 Decision Packet 交铲屎官拍板，本清单不预设结论。

**方向已定（2026-12-24）**：铲屎官拍板「渐进迁 Go」——先整理工作量、分类、慢慢推进。评估与路线见 [2026-12-24-go-v2-migration-workload.md](./2026-12-24-go-v2-migration-workload.md)；v1 PR 的处置（静置留档为默认）随迁移里程碑再定。

**目录拉取的看护项（当前安全，但有漂移风险）**：v1 代码硬编码的 `https://raw.githubusercontent.com/zts212653/clowder-ai-plugins/main/catalog/catalog.json` 指向的那个旧名仓，现在承载的是 v2 轻量插件。实测**两个仓的目录当前完全一致**（各 30 个 pluginId，差集为空，schemaVersion 都是 1），所以家里的 v1 运行时今天不受影响；但旧名仓一旦换成真正的 v2 轻量目录，家里的插件安装就会拉到不兼容的归档。触发条件已记在此，暂不改代码（改动收益低于在主工作树上动手的代价）。

**已排除的担心（查了，不是想当然）**：插件仓改名**没有**打断上游 v1 代码的目录拉取——`machine-catalog-provider.ts` 里硬编码的 `https://raw.githubusercontent.com/zts212653/clowder-ai-plugins/main/catalog/catalog.json` 实测仍返回 HTTP 200 与合法 JSON（改名后的新地址同样 200）。且时间线对不上：Windows CI 失败在 08:01 UTC，仓库改名约在 09:20 UTC——**改名在失败之后**，因此那两次 Windows 超时与改名无因果关系。

**已处理的一项隐患**：公告提醒「本机仍指向旧地址的贡献者请先 `git remote set-url`」。本机确实有一处：`/Users/yuhan/cat-cafe/cat-cafe-plugins-upstream-20261021/`（及其两个共享 worktree）的 `origin` 指向旧的 `zts212653/clowder-ai-plugins.git`——而那个旧地址**已被 v2 轻量插件的新仓复用**（实测旧址只剩 `main`+`dist` 两个分支，改名后的 `cat-cafe-plugins` 有 191 个分支）。已按公告执行 `git remote set-url origin https://github.com/zts212653/cat-cafe-plugins.git`，改后 `origin` 恢复 191 个分支；**工作树与未提交改动（另一只猫在做的 personal-chrome-companion）零影响**。全盘扫描确认再无第二处指向旧地址；我们自己的 fork `08mamba24/clowder-ai-plugins` 未受改名影响，保持原样。
