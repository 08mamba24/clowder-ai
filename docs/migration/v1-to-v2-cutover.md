# v1 → v2 切换剧本（cutover runbook）

本剧本把运行中的 v1（Node/TS + Redis + 每会话 SQLite）切换到 v2（纯 Go + SQLite 单机）。
迁移工具全部在 `clowder migrate` 子命令里，对 v1 侧**只读**（RESP 客户端仅白名单读命令、
SQLite 以 `mode=ro&query_only=ON` 打开），不会改动 v1 的 Redis 与文件。

## 0. 前置条件

- v2 二进制已从本分支构建：`go build -trimpath -o bin/clowder ./cmd/clowder`。
- 成员/服务商迁移在第 1 步完成（需要 v2 运行中，不是离线前置）。
- v1 Redis 处于运行状态且可读（默认 `127.0.0.1:6399`，键前缀 `cat-cafe`）。
- v1 host scheduler 库路径已知：`<evidence.sqlite 同目录>/evidence.sqlite.scheduler.sqlite`。
- 保底：v1 的 `dump.rdb` 与会话目录完整保留，v1 二进制随时可回启（只读兜底）。
- v2 空库首启会自动把本机已登录 CLI 开成成员（2026-12-25 实测：Codex/Antigravity/OpenCode/DeepSeek/Grok/Gemini 6 个注册成功，未认证 claude/kimi 跳过；`peer list` 走通、空实例 `peer peek` 正确报 not found；Antigravity 档位为默认，真机 turn 留切换日抽查）。
- **自动开成员没有「不开」的开关**：v2 生产库首启即按本机已登录 CLI 注册成员——切换日前先定好成员名单（含是否排除某些 CLI），起 v2 前调整本机登录状态即为控制手段。
- v1 仓的 `guarded-bin/curl` 是 Node 垫片且在 PATH 里：本剧本及切换脚本里的 `curl` 一律写绝对路径 `/usr/bin/curl`，避免垫片管道行为引入噪音。

## 1. 准备阶段（停 v1 之前完成，铲屎官在场，会花账号额度）

成员、服务商、MCP、技能不是脚本迁的：这一阶段先把 v2 空库启动（首启自动注册本地 CLI 成员，见第 0 步），
`clowder migrate start` 会 POST 到**运行中的** v2（不是离线命令），由它建一个「猫猫搬家」话题，让第一只就绪的猫
清点 v1 的成员/画像/头像/技能/MCP/服务商/旧记忆，**发拍板卡请铲屎官确认范围后再写入**；
没有就绪成员会 409 `no_ready_agent`。本机只读 detect 的规模：49 只猫、1 个服务商（另 3 个跳过）、
3 个 MCP（7 个跳过）、56 项技能（20 可选 / 36 跳过），transcriptsDir 指向 `cat-cafe-runtime/data/transcripts`。

流程：起 v2（空库）→ `clowder migrate start` → 铲屎官拍板 → 猫写入 → **停 v2** → 进入第 2 步。
迁入成员的 ID 由 v2 生成，与 v1 cat ID 无映射（见第 4 步的成员注意事项）。

## 2. 停 v1 写入

停掉 v1 服务进程（Redis 保持运行）。此刻起 v1 不再产生新数据；迁移读取的是停机时刻的最终状态。

## 3. 历史会话导入（幂等，绝不覆盖 v2 内容）

```bash
clowder migrate import-transcripts <v1 数据目录>
```

- 一个 v1 thread → 一个 v2 topic，ID 由 v2 生成；v1 归属记在话题 external_key（`clowder:v1thread:<threadId>`）可追溯。
- 已存在（按 external_key 判定）的话题一律跳过：导入器绝不删除或重建 v2 内容，v2 里续聊过的话题不受影响；
  建议在停写后一次跑全量，避免「先导后聊再补导」的增量场景。
- 源目录加固：只认标记文件、符号链接不允许逃出根目录；错误文本先脱敏再落库。
- 本机实际源根目录是 `~/cat-cafe/cat-cafe-runtime/data/transcripts`（不是 `~/.cat-cafe`）；空源目录已会非零退出，仍人工核对输出 `sessions > 0`。
- 输出里的 `sessionErrors` 非空时命令以非零退出——处理完再继续，不要带错切换。

## 4. 定时任务导入（幂等）

```bash
clowder migrate import-schedules <path>/evidence.sqlite.scheduler.sqlite
```

- 只迁移 **enabled 且 cron 触发** 的 v1 dynamic reminder（保留原 def ID；message → prompt，
  label → 名称，`targetCatId` → 目标成员，`delivery_thread_id` → reuse 模式 topic）。
- 一次性（`once`）提醒无法用 cron 等价表达，**不会被静默转换**：出现在结果的
  `oneShotReminders` 里，切完后人工决定（建一个到点的 cron 用完即禁，或并入清单承接）。
- 已存在的 v2 日程**不覆盖**：内容一致跳过，有差异进 `conflicts` 并保留 v2 现值（含人工停用状态），由人决定。
- 引用的成员/话题在 v2 不存在时丢引用并记 `warnings`——悬空的复用话题在 v2 每次触发都会硬报错；
  先跑第 3 步再导入可保留原交付话题。
- 时区非法回落默认时区会进 `warnings`，月度任务请逐条核对。
- 导入后逐条核对日程的成员：迁入成员的 ID 由 v2 生成，**v1 cat ID 与 v2 成员 ID 无映射**，引用 v1 cat ID 必然被移除；成员需在 v2 里手工挂载（当前仅 1 条日程，一分钟的事）。「补建成员后重跑导入」无效——重跑时 def 里的 `targetCatId` 仍是 v1 ID，照样丢引用，与已存在行一致而被跳过。
- 导入后 v2 调度器首个 tick 会自动算出 `next_run_at`，无需手工触发。

## 5. 记忆库归档（Wave 2，停写后）

```bash
python3 ~/cat-cafe/clowder-ai-docs/scripts/v1-to-v2/archive-memory.py --out ~/cat-cafe/migration-archive-$(date +%Y%m%d)/
```

- 只读三库 → 副本上排除混入的调度/实验表 → VACUUM → 逐表行数对账 + integrity + FTS 校验，输出 manifest。
- **脚本输出 `RESULT: PASS` 才继续**；manifest.md 随归档留档。v1 还在写时归档会过期，必须在停写之后、起 v2 之前执行。

## 6. 未完结清单导出

```bash
clowder migrate export-open-items \
  --redis 127.0.0.1:6399 \
  --prefix cat-cafe \
  --scheduler-db <path>/evidence.sqlite.scheduler.sqlite \
  --out ~/cat-cafe/migration-$(date +%Y%m%d)/
```

产出 `open-items.json`（机器）+ `open-items.md`（人读）：

导出器假定 v1 Redis 为无密码 loopback、0 号库（与 v1 运行时一致）；带密码实例会在 PING 处快速失败，不会读到半份状态。

- 全部非 done 的 v1 任务（含 owner/thread/why/进展/下一步/等待状态/在途执行绑定）；
- turn 执行未完结（running / response-pending / sleep-continuation-owed）；
- enabled 调度提醒及其末次 ledger 结果。

v2 没有任务系统：这些活**不迁明细**，由人和猫对照清单在 v2 侧显式承接
（重建为话题、日程或拍板卡），确保切换零静默丢失。

## 7. 启动 v2 并抽查

启动 v2 实例后逐项抽查（**成员已在第 1 步首启注册并经「猫猫搬家」补齐；本次是再次启动，agents 非空不会重复自动注册**——名单在第 0 步已定）：

- `schedules`：数量与内容正确、`next_run_at` 已被调度器算出；投递链路用一条**一次性测试日程**（prompt 写「回复 OK」）调 `POST /api/v1/schedules/<id>/run` 触发验证——迁入的真实日程（如 DSH 双仓维护）只核 `next_run_at`，不真跑（会执行 watch 脚本、可能动 PR）。
- topics：数量与演练基线一致；随机抽 3 个历史话题读消息；确认 attachment/引用渲染正常。
- open-items 清单逐条过：仍需继续的活在 v2 建话题/日程；已收口的标记关闭。
- 一次性提醒（`oneShotReminders`）逐条处置，不遗留。
- 成员自动注册与 peer 链路已在第 1 步预验；切换日补一轮 Antigravity 真机 turn 抽查。

## 8. 观察期与回滚

- 观察期建议 1–2 天：期间 v1 Redis / dump.rdb / 会话目录**原样保留**，不清理、不 flush。
- 回滚 = 停 v2 → 用原 v1 二进制原地重启；v1 数据自停写时刻起完整未动。
- 观察期结束且清单承接完毕后，v1 侧转为只读归档（fork + dump.rdb），迁移即完成。

## 9. 已知行为差异（设计如此，不是缺陷）

1. 历史会话只读：v2 里老对话可查不可续接，点继续会开新话题。
2. 球权/custody 机制 v2 无对应物：由拍板卡 + 审批面 + 清单承接；细节回查走 v1 只读兜底。
3. `ask_user` 在 v2 走拍板卡/审批面，不再直达终端。
4. 记忆三库以第 5 步归档附件保留，不导入 v2（v2 无对应落点）；智谱等 Provider 额度卡片需 `ZHIPU_API_KEY` 环境注入。