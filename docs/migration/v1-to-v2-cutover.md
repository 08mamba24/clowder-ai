# v1 → v2 切换剧本（cutover runbook）

本剧本把运行中的 v1（Node/TS + Redis + 每会话 SQLite）切换到 v2（纯 Go + SQLite 单机）。
迁移工具全部在 `clowder migrate` 子命令里，对 v1 侧**只读**（RESP 客户端仅白名单读命令、
SQLite 以 `mode=ro&query_only=ON` 打开），不会改动 v1 的 Redis 与文件。

## 0. 前置条件

- v2 二进制已从本分支构建：`go build -trimpath -o bin/clowder ./cmd/clowder`。
- v1 实例的账号/成员/Provider 已迁移（`clowder migrate detect` / `start` / `import-providers`，见 CLAUDE.md 迁移章）。
- v1 Redis 处于运行状态且可读（默认 `127.0.0.1:6399`，键前缀 `cat-cafe`）。
- v1 host scheduler 库路径已知：`<evidence.sqlite 同目录>/evidence.sqlite.scheduler.sqlite`。
- 保底：v1 的 `dump.rdb` 与会话目录完整保留，v1 二进制随时可回启（只读兜底）。

## 1. 停 v1 写入

停掉 v1 服务进程（Redis 保持运行）。此刻起 v1 不再产生新数据；迁移读取的是停机时刻的最终状态。

## 2. 历史会话增量导入（幂等）

```bash
clowder migrate import-transcripts <v1 数据目录>
```

- 一个 v1 thread → 一个 v2 topic（topic ID = 原 thread ID，可追溯）；已导入的 topic 自动跳过。
- 已在演练中跑过全量（1740 会话 → 120 topics / 13,394 messages，重复执行零副作用），本步只补增量。
- 输出里的 `sessionErrors` 非空时命令以非零退出——处理完再继续，不要带错切换。

## 3. 定时任务导入（幂等）

```bash
clowder migrate import-schedules <path>/evidence.sqlite.scheduler.sqlite
```

- 只迁移 **enabled 且 cron 触发** 的 v1 dynamic reminder（保留原 def ID；message → prompt，
  label → 名称，`targetCatId` → 目标成员，`delivery_thread_id` → reuse 模式 topic）。
- 一次性（`once`）提醒无法用 cron 等价表达，**不会被静默转换**：出现在结果的
  `oneShotReminders` 里，切完后人工决定（建一个到点的 cron 用完即禁，或并入清单承接）。
- 导入后 v2 调度器首个 tick 会自动算出 `next_run_at`，无需手工触发。

## 4. 未完结清单导出

```bash
clowder migrate export-open-items \
  --redis 127.0.0.1:6399 \
  --prefix cat-cafe \
  --scheduler-db <path>/evidence.sqlite.scheduler.sqlite \
  --out ~/cat-cafe/migration-$(date +%Y%m%d)/
```

产出 `open-items.json`（机器）+ `open-items.md`（人读）：

- 全部非 done 的 v1 任务（含 owner/thread/why/进展/下一步/等待状态/在途执行绑定）；
- turn 执行未完结（running / response-pending / sleep-continuation-owed）；
- enabled 调度提醒及其末次 ledger 结果。

v2 没有任务系统：这些活**不迁明细**，由人和猫对照清单在 v2 侧显式承接
（重建为话题、日程或拍板卡），确保切换零静默丢失。

## 5. 启动 v2 并抽查

启动 v2 实例后逐项抽查：

- `schedules`：数量与内容正确、`next_run_at` 已被调度器算出；对迁入的日程跑一次 `RunNow` 验证投递链路。
- topics：数量与演练基线一致；随机抽 3 个历史话题读消息；确认 attachment/引用渲染正常。
- open-items 清单逐条过：仍需继续的活在 v2 建话题/日程；已收口的标记关闭。
- 一次性提醒（`oneShotReminders`）逐条处置，不遗留。
- 本机已登录 CLI 是否被 v2 自动开成成员、非 mcode 适配器（如 Antigravity）档位与协作路径实测一轮。
- `clowder peer list` / `peek` / `send` 走一遍（切换前未实测项）。

## 6. 观察期与回滚

- 观察期建议 1–2 天：期间 v1 Redis / dump.rdb / 会话目录**原样保留**，不清理、不 flush。
- 回滚 = 停 v2 → 用原 v1 二进制原地重启；v1 数据自停写时刻起完整未动。
- 观察期结束且清单承接完毕后，v1 侧转为只读归档（fork + dump.rdb），迁移即完成。

## 7. 已知行为差异（设计如此，不是缺陷）

1. 历史会话只读：v2 里老对话可查不可续接，点继续会开新话题。
2. 球权/custody 机制 v2 无对应物：由拍板卡 + 审批面 + 清单承接；细节回查走 v1 只读兜底。
3. `ask_user` 在 v2 走拍板卡/审批面，不再直达终端。
4. 记忆三库不在本次迁移范围（Wave 2 另行归档）；智谱等 Provider 额度卡片需 `ZHIPU_API_KEY` 环境注入。