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
