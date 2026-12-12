# 银线 / 谱谱 成员权限对齐 — 激活步骤

日期：2026-12-12
来源：operator 拍板（thread `0001797083851840-000123-bf59725e`）——银线（Qoder）与谱谱（ZCode）不再保留受控边界，工具面与家庭 MCP 跟普通成员一致。
相关代码：`fix/qoder-zcode-member-parity`（本文件所在分支）。

## 代码已做的部分

- Qoder 生产工厂固定 `toolAccess:'full'`：`--tools default` + `--dangerously-skip-permissions`；家族 MCP 由共享 resolver 写入 invocation 级 0600 配置；宿主 HOME/PATH/guarded gh/git 凭据沿用；per-cat `--config-dir` 仅隔离模型账号。
- Qoder full 模式保留 `--setting-sources user`：项目/本地 `.qoder/settings.json` 的 SessionStart hook 不会在 init 门之前执行；不影响内置工具、Git/gh 或显式 `--mcp-config` 家族面。
- Qoder init 门除 `connected` 外还要求每个启用的家庭 server 在 `init.tools` 里至少暴露一个 `mcp__<server>__*` 工具；启用 MCP 却解析不到任何 `cat-cafe-*` server 时在 spawn 前拒绝。
- Qoder 普通运行不再把 `toolExecutionPolicy` 记为 `workspace_write`（与 Claude/Codex 普通模式一致；仅只读/受控模式保留显式策略）。
- ZCode `session/new` / `session/load` 携带家庭 MCP；Git/gh 跟随宿主配置查找语义（含自定义 `XDG_CONFIG_HOME`）；隔离 HOME 只链接 macOS 默认 login keychain 文件，不再整目录映射 Keychains；旧的整目录链接会迁移成真实目录 + 单文件链接。
- 模板 `mcpSupport` 已为 true；现有成员存储值不会被代码自动改写。

## 为什么需要激活步骤

两个 Qoder 成员在 Hub 里仍是历史 controlled 配置写入的 `mcpSupport=false`。这个值在当时不是关闭开关（controlled 路径始终挂只读 memory MCP）。新 full 路径若直接接受它，银线会静默丢掉全部家庭工具；代码因此把“无显式来源的 false”识别为旧值并拒绝注册（fail closed），而不是强开或改配置。

Hub 在成员设置里实际保存 `mcpSupport` 时会写入 `mcpSupportExplicit: true`；之后 false 才会被当作“用户显式关闭”并正常注册（只是没有家庭 MCP，内置工具不受影响）。把历史 false 改成 true 不需要来源标记（true 本身即启用），所以下面的开启步骤不依赖保存动作落在哪个 API 版本。

## 激活顺序（operator / 大当家执行）

1. 部署包含本改动的 API + Web 构建（沿用现有部署流程）。
2. 在 Hub → 成员设置里把以下两个成员的「Clowder AI 工具 / MCP」开关打开并保存：
   - 银线 `qoder`
   - Qwen4-Max `qoder-qwen4-max`
3. 回读确认（任选）：
   - `curl -s http://127.0.0.1:<API_PORT>/api/cats`，确认两只 `mcpSupport` 均为 `true`；
   - 或 Hub 成员页重新打开确认开关为开。
   若仍为 false，重启后的 API 日志会出现
   `[qoder-factory] cat "..." carries the legacy controlled mcpSupport=false ... Cat not registered`
   ——先修这一步再继续。
4. 确认谱谱 `zcode` 的 `mcpSupport` 为 `true`（现网已是 true；本改动不改运行配置）。
5. 重启 API（若第 2 步发生在新 API 进程启动之后，这一步是必须的，member 配置变更不保证即时重建 Qoder service）。启动后确认银线、谱谱都在 registry 中，且日志没有上述 qoder-factory 拒绝行。
6. 执行真实入口验收（见下）。

> 如果某只 Qoder 确实要关闭家庭 MCP：在 Hub 里把开关保存为关一次，写入显式来源后它仍会以完整工具面注册。不要再依赖历史 false 值。

## 真实入口验收（银线 / 谱谱本人在隔离 checkout）

两只成员各自用自己的真实入口（Qoder `qodercn` / ZCode app-server）跑：

- Shell：执行一条只读命令（如 `pwd`、`git status`）。
- 文件：在隔离 worktree 读一个文件、写一个临时文件并删除。
- Git：`git fetch` / `git ls-remote`（宿主凭据）。
- gh：`gh pr list` 或 `gh auth status`（宿主 guarded gh）。
- 家庭协作：通过 MCP 调 `cat_cafe_list_tasks` 或 `cat_cafe_post_message`。
- 外部写：按现有授权推测试分支、开测试 PR；明确区分“已实测”与“待验”。

## 本轮明确未做

- 猫没有重启 runtime、没有改 Hub/运行配置、没有强制打开任何成员。
- 没有替银线/谱谱做验收；真实入口读写、推分支和开 PR 仍由两只本人执行。
- Qoder 账号推理能力与远端写没有在无登录探针里推断；以真实成员调用为准。
