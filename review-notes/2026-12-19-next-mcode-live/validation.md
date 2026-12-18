# upstream/next 候选的 MiCode 原生压缩隔离实盘验收

- 候选 HEAD：`d47132cb00261daee79eb3295929e0968dd7b84d`。MiCode 压缩在 `fc165541d` 从 origin/main 的 #93、#94 移植到现行成员服务，准入修复在 `54980fbfa`。
- 入口：候选的现行成员服务 `configured-acp-member`，启动形态与 Hub 为 MiCode 成员保存的一致（`/opt/homebrew/opt/node@24/bin/node /opt/homebrew/lib/node_modules/@minimax-ai/code/cli.js acp`），由 `isMcodeAcpLaunch` 识别。压缩走真实的 `native-session-control-routes` 处理器、`ContextEpochOwner` 与 `SessionChainStore`，只省略网络套接字（Fastify `inject`）。
- 隔离：沿用 [PR #93 的做法](../2026-12-18-mcode-compact/validation.md)。`~/.minimax/config.yaml` 与 `auth` 复制到私有临时目录（0700），按 authHome 哈希重新索引，`MINIMAX_DATA_DIR` 指向该副本。日用配置与凭据只读，修改时间停在 12-18 19:15，早于验收；未重启日用，未对日用会话压缩。
- 清理：从创建隔离根起，设置失败、运行失败和 `SIGINT`/`SIGTERM` 都经过同一个清理，进程退出钩子兜底，私有副本不会比运行活得久。验证见下节。
- 环境：Node 24.22.3，官方 cli.js（MiniMax Code 0.8.8），净化后的进程环境。脚本为 [live-acceptance.mjs](live-acceptance.mjs)，原始结果为 [native-results.json](native-results.json)。

| 成员模型 | 首轮 | 压缩 | 压缩耗时 | 压缩后续聊 |
| --- | --- | --- | --- | --- |
| `minimax/MiniMax-M3#none-thinking` | `saved` | 200，`observed`，epoch 2，cursor preserved | 6.0 秒 | 同一会话，答出口令 |
| `minimax/MiniMax-M4` | `saved` | 同上 | 6.7 秒 | 同一会话，答出口令 |
| `minimax/MiniMax-M3.1-Flash` | `saved` | 同上 | 3.2 秒 | 同一会话，答出口令 |
| `minimax/DeepSeek-Flash` | `saved` | 同上 | 3.9 秒 | 同一会话，答出口令 |

每个模型的流程相同：首轮新建原生会话并记下一个随机口令；三轮填充经 `session/load` 续同一会话；压缩经真实路由，日记计数为 1，压缩后租约计数为 0；随后在同一原生会话追问，会话 ID 不变并答出口令。全程只有一次冷启动。

## 清理的验证

[verify-cleanup.mjs](verify-cleanup.mjs) 只用合成账号数据，不涉及真实凭据、CLI 和网络：

| 路径 | 失败阶段 | 私有副本 |
| --- | --- | --- |
| 凭据文件缺失 | 复制 | 已删除 |
| 凭据文件无法解析 | 复制 | 已删除 |
| 成员无法构造 | 构造 | 已删除 |
| 首轮等待 CLI 时收到 `SIGTERM` | 运行 | 已删除，进程按信号退出 |

修复前的脚本在第一条路径上失败后留下副本（先红，日志 `tmp-origin/cleanup-red-old-script.log`）；修复后四条全过（`tmp-origin/cleanup-green-verify-cleanup.log`）。

## 观察与边界

- 真实 mcode 在 `/compact` 应答后没有上报 `usage_update`，四次都是 `contextUsageStatus: unavailable`，`contextHealth` 保持为空；普通回合有 `usage_update`。用量写入 `contextHealth` 的路径只有协议夹具覆盖。
- `/compact` 的线上请求超时是 ACP 客户端对 prompt 请求的 1 小时下限，压缩期限由控制器自己的 120 秒 deadline 约束并在超时时取消会话，二者不冲突。
- 没有覆盖：浏览器工作台流程、经由网络套接字的 HTTP、multiplex 模式。成员配置陈旧后的线上行为由 [mcode-compaction-admission.test.js](../../packages/api/test/acp/mcode-compaction-admission.test.js) 的受控 ACP 线覆盖。
- MiniMax CLI 会在临时目录下按私有根的同名镜像一份已脱敏的运行事件，清理一并带走。它建的 `minimax-plugin-hooks/` 是固定名字，可能被其它 mcode 进程共用，脚本不动它。
- 第一次运行因脚本从事件取正文的字段写错（应为 `content`）而误报续聊失败，产品行为无异常；修正后 M3 重跑通过。表中与结果文件里的 M3 是最终版脚本的运行，另外三个模型各跑一次，用的是清理作用域修正前的归档脚本，流程相同。
- 更正：陈旧成员的压缩经既有路由返回 `409 NATIVE_SESSION_UNAVAILABLE`，`54980fbfa` 提交正文里的 503 为误记。
