# 验证回执

- 基线：原Mcode ACP service无手动压缩，前端仅凭sessionId启用按钮。8项前端新增回归先红后绿。
- 后端RED：同时点击两个请求均200并启动两次provider command；修复为第二个409、仅一次native命令。原生实测揭示token不一定下降，对应新回归先红后绿；以native完成回执判定。
- 后端：88项ACP客户端、factory、pool退休、native route/control定向测试通过；fork compatibility API171 + MCP6通过。
- 前端：120项组件测试通过，包含classic/v2、跨thread能力不可借用、成功后刷新原session、not_needed、失败和旧卡片期望ID。
- 完整API build、更新后API TypeScript、web tsc和targeted Biome error-level通过。
- 实物：四模型原生压缩与相同session口令续聊均通过。M4、M3.1-Flash、DeepSeek-Flash经真实API handler→ACP service→MiniMax CLI，epoch=2/cursor preserved、日记计数=1；最终M3再验该链路与contextHealth用量刷新。
- 浏览器：真实React组件+受控HTTP API fixture五态全通过，0页面JS错误；不把mock浏览器当作原生验收。PNG及result.json在assets/screenshots/mcode-native-compact。Hub preview回执queued/thread_inactive，不声称已展示。
- 开发工位从c5c1e7e19a继续，未改日用配置、未重启日用、未对日用会话压缩。合入后仍须Alpha隔离验收及另行授权激活。

实测环境：宿主mcode绝对路径的shebang可选到Node26，SQLite ABI不符；验收直接用Node24 ABI137启动同一官方cli.js，没有重装或改CLI。隔离native auth副本按官方文件存储的authHome哈希重新索引，仅测试目录内；原用户配置只读，源凭证generation/expiry与测试副本一致，未触发源凭证轮换。

原生usage_update有时晚于/compact应答；现在用同session的只读/context补读，native成功边界先提交，后续metadata失败不丢epoch/日记。绝对120秒deadline覆盖全部步骤。


## PR #93 第一轮复审修复

Finding source: message:0001797593996564-000131-907d2691，reviewed HEAD 83ccb4fd73298367904cdf991ba5b0ebbaca279c。两项意见均成立，修复保持原四成员范围。

- P1 根因：session owner/leaseCount 只能在进程就绪并登记 affinity 后排他。现在严格池在 acquire 第一个 await 前预约 poolKey + sessionId，普通 invoke 和控制共用该占用；rememberSession 将首次新建或恢复的别名纳入同一租约，release/初始化失败释放。不同 session 的 multiplexing 不互锁。
- P1 超时：HTTP deadline 与底层 RPC drain 分开。晚到 load 未结束前租约继续保留，不能重入；到达后不发过期 /compact，drain 后可以重试与续聊。控制器 onSettled 只负责真实操作的租约生命周期。
- P2 根因：元数据补读被当成动作结果。明确原生完成回执后，/context 缺失、失败或超时返回成功并标注 contextUsageStatus=unavailable；callback 与返回结果沿同 eventId 去重。classic/v2 都刷新原记录并显示“上下文已压缩，可以继续原会话 · 用量暂未更新”，不伪造用量。
- RED：旧版冷池 initialize 与首次 load 的交错复现双写；load 超时后第二请求继续进入。真实 Fastify→控制器→内存 store 的 metadata 缺失回 502；classic/v2 两项提示断言失败。日志：/tmp/mcode-r2-{red,api-red,ui-red}.log。
- GREEN：Node 24.22.3，96 项后端定向（含 16 项真实 pool/service 冷/热、两个方向、single/multiplex、超时重入、初始化失败、不同会话并行），103 项侧栏测试，fork API171 + MCP6；API 与 web tsc、Biome error-level、diff check 通过。日志：/tmp/mcode-r2-{expanded,web,compat,tsc,web-tsc,biome}.log。
- Chromium 六态通过，0 pageErrors。新增 usage_unavailable 走生产 React→HTTP→真实 Fastify handler→压缩控制器→内存 store，ACP 回复是明确标注的受控故障夹具；DOM 断言原记录计数=1。复用首轮四模型真实 native 同 session 续聊证据，本轮未重复模型调用。截图 usage_unavailable.png 与 result.json 在 assets/screenshots/mcode-native-compact。
- 托管测试预览 5418 曾 running/origin=launchd，HTTP200。Hub preview 回执 unconfirmed/no_matching_client，未声称展示成功。结束后 launcher 回 registration_retired（exit3）、registered=false、commandGroup=absent；没有完整资源结算回执，不将其写成 full-stop。
