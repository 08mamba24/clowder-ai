# PR #101 原生压缩工作目录的隔离实盘验收

- 候选：`d327326cd23bfc8aa176f22a22791caf4357c3c5`，PR #101 的 squash 合入提交，树与复审通过的 `097aac781d` 相同。基线：`5dc9d4b0a146e29662eec6f96a7f4ceabb98a82c`，合入前的 main。
- 起因：雪玳点击「压缩上下文」弹出「原生压缩失败」。压缩路由把会话记录上的工作目录传给 mcode 控制器，而调用管线给 ACP 载体的会话记录从不写这个字段，控制器于是在服务根目录里加载会话。
- 入口：与 [12-19 的验收](../2026-12-19-next-mcode-live/validation.md) 相同，即候选的现行成员服务 `configured-acp-member`、真实压缩路由和官方 MiniMax Code 0.8.8（`/opt/homebrew/opt/node@24/bin/node /opt/homebrew/lib/node_modules/@minimax-ai/code/cli.js acp`）。压缩经回环 socket 上的真实 HTTP 调用。
- 模型 `minimax/MiniMax-M3.1-Flash`，Node 24.22.3。脚本为 [live-acceptance.mjs](live-acceptance.mjs)，原始结果为 [baseline-results.json](baseline-results.json) 与 [native-results.json](native-results.json)。

## 与前两次验收的不同

#93 和 12-19 的验收都看不到这个缺陷，原因在夹具：#93 给会话记录手工写了 `workingDirectory`，两次验收又都让成员服务根目录、会话目录和对话目录是同一个目录。本次按生产形态搭建：

1. 会话记录按调用管线的写法建档，只带原生会话 ID，不带工作目录。
2. 成员服务的根目录（`hub-root`）与对话的项目目录（`conversation-project`）是两个目录。
3. 每一轮对话都显式在对话目录里运行，线程的 `projectPath` 指向对话目录。

记录方式是包装成员服务实际使用的 `AcpClient`，记下每次 `session/new`、`session/load` 收到的目录，再原样转调。

## 结果

| | 基线 `5dc9d4b0a1` | 合入后 `d327326cd2` |
| --- | --- | --- |
| 首轮 | 在对话目录新建原生会话，答 `Saved.` | 同左 |
| 三轮填充 | `session/load` 在对话目录 | 同左 |
| 压缩时 `session/load` 的目录 | `hub-root`，即服务根目录 | `conversation-project` |
| 压缩响应 | 502 `NATIVE_COMPACTION_FAILED`，25 毫秒 | 200，`observed`，epoch 2，cursor preserved，5.8 秒 |
| 压缩日记 | 未写入 | 计数为 1 |
| 压缩后续聊 | 脚本在此停止 | 同一原生会话 ID，答出首轮记下的口令 |

基线把会话加载到服务根目录后，mcode 在 25 毫秒内拒绝。前端文案「原生压缩失败」只对应 `NATIVE_COMPACTION_FAILED`，与雪玳看到的弹窗一致。

## 隔离与清理

- `~/.minimax/config.yaml` 与 `auth` 复制到私有临时目录（0700），按 auth 目录的哈希重新索引，`MINIMAX_DATA_DIR` 指向该副本。进程环境经过净化，只保留 `PATH`、`HOME`、`TMPDIR`、`LANG`。
- 日用配置、凭据、会话只读；未写入，未重启日咖，未对日用会话操作。
- 清理逻辑与 12-19 相同：创建失败、运行失败和 `SIGINT` / `SIGTERM` 都经过同一个清理，进程退出钩子兜底，其验证见 [verify-cleanup.mjs](../2026-12-19-next-mcode-live/verify-cleanup.mjs)。两次运行的结果文件都记录 `privateDataRemoved: true`，运行后临时目录下没有残留。
- 成员服务停止后，ACP 启动目录 `/tmp/cat-cafe-acp-bootstrap-uid-501/hub-root-mcode-acceptance-*` 不会自动回收。本次留下两个空目录，已手动删除。
- 脚本要从仓库之外的目录运行。加载进来的 API 模块在没有配置数据目录时，会在当前目录下写 `data/logs`。入库的结果来自最终版脚本在仓库之外的两次运行。

## 观察与边界

- `contextUsageStatus: unavailable`，`contextHealth` 为空：真实 mcode 在 `/compact` 后没有上报 `usage_update`，与 12-19 的观察一致。
- 没有覆盖：
  - 浏览器工作台流程。日咖激活后由铲屎官实测，见下一节。
  - Alpha Hub 的实际端口。`alpha-worktree.sh` 要求从 main 分支的主 checkout 运行，而主 checkout 当时停在别的分支且有未提交改动，本次没有启动 Alpha。
  - multiplex 模式。
  - 其它 mcode 成员模型。目录解析与模型无关，四种 mcode 成员由控制器与会话托管的受控 ACP 测试覆盖。
- 原始 ACP 日志没有入库；结果文件记录了全部 `session/new`、`session/load` 收到的目录。

## 日咖激活后的实测（2026-12-22 06:29–06:33 UTC）

日咖在 06:24 UTC 重启到 `0c09bf094d` 后，铲屎官在网页上点了 9 次「压缩上下文」。下表取自 `cat-cafe-daemon.log`，按请求逐条对上；原始日志随下次重启清空，没有入库。

| 时间（UTC） | 猫 | 对话 | HTTP 结果 | 原生压缩耗时 |
| --- | --- | --- | --- | --- |
| 06:29:31 | 雪玳 `mcode-ds-volc` | PR #101 所在对话 | 30.1 秒时被客户端中止 | 66.2 秒 |
| 06:29:45 至 06:30:19，共 4 次 | 雪玳 | 同上 | 409，会话忙，3–6 毫秒 | 未发起，上一次仍在进行 |
| 06:32:13 | 银珀 `mcode-qwen-max` | 另一对话 | 30.1 秒时被客户端中止 | 30.0 秒，响应在客户端中止后 1.9 秒到达 |
| 06:32:56 | 墨玳 `mcode-ds-bailian` | 另一对话 | 30.1 秒时被客户端中止 | 74.5 秒 |
| 06:32:57 | 雪玳 | 另一对话 | 30.1 秒时被客户端中止 | 73.8 秒 |
| 06:32:58 | 银珀 | 另一对话 | 200，28.2 秒 | 28.1 秒 |

- 目录修复成立：5 次 `session/load` 全部发生在对话目录并带结果返回。PR #101 所在对话是 `/Users/yuhan/cat-cafe/clowder-ai`，另一对话是 `/Users/yuhan/codespace/cannbench-s2-a3`；Hub 进程的工作目录是 `/Users/yuhan/cat-cafe/cat-cafe-runtime/packages/api`。
- 这次失败与目录无关。网页端 `packages/web/src/utils/api-client.ts` 的通用请求期限是 30 秒，压缩请求沿用了它。客户端到期放弃后，路由继续运行到原生一侧返回，期间再次点击得到 409。
- 隔离验收没有暴露这一点：那里的会话只有五轮，压缩 5.8 秒完成。真实会话的耗时取决于模型，实测 28–75 秒。
- 修复：压缩请求改用独立的期限 170 秒。服务端有两段先后进行的预算：载体准入与初始化最多 30 秒（`acp-stdio-leases.ts`），拿到租约后原生压缩再计 120 秒（路由的 `timeoutMs`）。170 秒在两段之和 150 秒之外，给路由读写和传输留了余量，也小于同源代理的 190 秒。第一版取的 150 秒正好压在两段预算之和上，没有余量，经复审改正。
- 被中止的请求确实写入了压缩记录。复审时砚砚62 读取会话列表，`compressionObservation` 在本对话雪玳 06:30:40、另一对话雪玳 06:34:11、墨玳 06:34:13 持久化，都在原请求断开之后，与上表原生压缩返回的时刻一致。银珀的最新记录对应 28.2 秒的第二次，第一笔仅凭最新记录无法单独确认。日志本身看不到这些：路由成功时不写日志。
