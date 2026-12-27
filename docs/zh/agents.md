---
title: 编程智能体
description: 让 Claude Code、Codex 等智能体在身边运行任务，并在 Lys 中汇报进度。
---

# 编程智能体

在 Lys 中运行的智能体可以像你一样使用 `lys` 命令：在下方窗格里启动开发服务器、把评审交给另一个智能体、等待测试跑完，并在受阻时告诉你。

<a id="install-the-skill"></a>
## 安装技能

```sh
lys skill setup
```

这会安装两样东西：

- 一个**技能**，教智能体使用命令行。Claude Code 从 `~/.claude/skills/lys` 读取，CodeBuddy Code 从 `~/.codebuddy/skills/lys` 读取；Codex、OpenCode 等智能体从 `~/.agents/skills/lys` 读取。
- 一个**钩子**，在智能体开始会话时运行。它告诉智能体自己位于哪个 Lys 会话和窗格，省得它花时间去查；如果你给会话起过名字，它也会告诉智能体不要改动。它还会把智能体自己的会话告诉 Lys，这样 lysd 重启后（比如电脑重启之后），智能体就能[接上之前的对话](./sessions.md#lysd)。

对于你已安装的智能体，钩子会放在各自查找钩子的位置：

| 智能体         | 钩子位置                                              |
| -------------- | ----------------------------------------------------- |
| Claude Code    | `~/.claude/settings.json` 中的 `SessionStart` 钩子    |
| CodeBuddy Code | `~/.codebuddy/settings.json` 中的 `SessionStart` 钩子 |
| Codex          | `~/.codex/hooks.json` 中的 `SessionStart` 钩子        |
| Pi             | 扩展 `~/.pi/agent/extensions/lys.ts`                 |
| OMP            | 扩展 `~/.omp/agent/extensions/lys.ts`                |
| PiG            | 扩展 `~/.pig/agent/extensions/lys.ts`                |
| OpenCode       | 插件 `~/.config/opencode/plugins/lys`                |

如果 `CLAUDE_CONFIG_DIR`、`CODEBUDDY_CONFIG_DIR`、`CODEX_HOME`、`PI_CODING_AGENT_DIR`、`PI_CONFIG_DIR`、`PIG_CODING_AGENT_DIR`、`PIG_HOME` 或 `XDG_CONFIG_HOME` 改变了智能体文件的位置，Lys 会跟着走，并且不会改动各设置文件里的其他内容。

传入 `--agent` 并指定 `claude`、`codebuddy`、`codex`、`pi`、`omp`、`pig`、`opencode` 或 `agents`，可以只为一个智能体安装。只需安装一次：技能是指向 Lys 自己那份副本的链接，会随 Lys 更新而更新；Pi、OMP、PiG 和 OpenCode 的插件，Lys 也会保持为最新。`lys skill status` 会告诉你各部分是否为最新。

```sh
lys skill status    # 已安装什么，是否为最新
lys skill show      # 打印技能内容
lys skill remove    # 卸载技能和钩子
```

钩子只对安装之后启动的智能体会话生效，而且智能体可能会先征求你的同意：

- **Claude Code** 只在你信任的文件夹中运行钩子。
- **Codex** 会请你批准新钩子：用 `/hooks` 批准 Lys 的钩子。
- **OpenCode** 在其后台服务启动时加载插件：趁没有会话在忙时，运行一次 `opencode service restart`。

OpenCode 在后台服务而非窗格中运行智能体的命令，所以这些命令拿不到 `LYS_SESSION` 和 `LYS_PANE`。Lys 会改为把窗格告诉智能体，由它显式指定为目标。出于同样的原因，OpenCode 智能体执行的 `lys report` 无法到达它的窗格。

在 Lys 之外，钩子什么也不做。

## 智能体能做什么

在身边运行任务：

```sh
lys split --down -- npm run dev
lys new -n review -- claude
```

操控它并读取结果：

```sh
lys prompt review "review the changes in src/auth"
lys wait tests --for idle,error --timeout 10m
lys read tests -n 60
```

在旁边跑测试，并读取失败信息：

```sh
pane=$(lys split --down -- go test ./...)
lys wait "$pane" --exit || lys read "$pane" -n 80
```

告诉你进展如何：

```sh
lys report working "Migrating the database" --progress 40
lys report blocked "Approve the production deploy?"
lys report done "Deployed to staging"
```

`blocked` 报告会把会话变为*等待中*并通知你，所以智能体只应在离开你就无法继续时使用它。

## 远程控制

开启**远程控制**后（默认开启，位于**设置 › 智能体**），智能体还能操控应用本身：用 `lys focus` 显示某个会话，用 `lys do` 执行菜单操作，或用 `lys browser` 操控浏览器窗格。设置 `remote-control = false` 可将其关闭，让智能体只能操作自己的会话。

## 环境变量

每个窗格都会获得：

| 变量           | 值                             |
| -------------- | ------------------------------ |
| `LYS_SESSION` | 窗格所在会话的 id              |
| `LYS_PANE`    | 窗格的 id                      |

检查 `$LYS_PANE` 即可判断脚本是否运行在 Lys 中。
