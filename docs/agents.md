---
title: Coding Agents
description: Teach Claude Code, Codex and other agents to run work beside themselves and report their progress in Lys.
---

# Coding Agents

Agents running in Lys can use the `lys` command like you do: start a dev server in a pane below them, hand a review to a second agent, wait for tests, and tell you when they're blocked.

## Install the skill

```sh
lys skill setup
```

This installs two things:

- A **skill** that teaches agents the CLI. Claude Code reads it from `~/.claude/skills/lys`, CodeBuddy Code from `~/.codebuddy/skills/lys`, and Codex, OpenCode and other agents from `~/.agents/skills/lys`.
- A **hook** that runs as an agent starts a session. It tells the agent which Lys session and pane it's in, so it doesn't spend time finding out, and tells it to leave a session you named alone. It also tells Lys the agent's own session, so that after lysd restarts, as after a reboot, the agent [picks up its conversation](./sessions.md#lysd).

The hook goes where each agent looks for one, for the agents you have installed:

| Agent          | Where the hook goes                                   |
| -------------- | ----------------------------------------------------- |
| Claude Code    | A `SessionStart` hook in `~/.claude/settings.json`    |
| CodeBuddy Code | A `SessionStart` hook in `~/.codebuddy/settings.json` |
| Codex          | A `SessionStart` hook in `~/.codex/hooks.json`        |
| Pi             | An extension, `~/.pi/agent/extensions/lys.ts`        |
| OMP            | An extension, `~/.omp/agent/extensions/lys.ts`       |
| PiG            | An extension, `~/.pig/agent/extensions/lys.ts`       |
| OpenCode       | A plugin, `~/.config/opencode/plugins/lys`           |

Lys follows `CLAUDE_CONFIG_DIR`, `CODEBUDDY_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `PIG_CODING_AGENT_DIR`, `PIG_HOME` and `XDG_CONFIG_HOME` when they move an agent's files, and leaves the rest of each settings file as it was.

Pass `--agent` with `claude`, `codebuddy`, `codex`, `pi`, `omp`, `pig`, `opencode` or `agents` to set up one agent only. Setup is once: the skill is a link to Lys's own copy, which follows Lys as it updates, and Lys keeps the Pi, OMP, PiG and OpenCode plugins current too. `lys skill status` tells you whether each part is current.

```sh
lys skill status    # what's installed, and whether it's current
lys skill show      # print the skill
lys skill remove    # uninstall the skill and the hooks
```

The hook works only in agent sessions started after setup, and agents may ask first:

- **Claude Code** runs hooks only in folders you trust.
- **Codex** asks you to approve a new hook: approve Lys's with `/hooks`.
- **OpenCode** loads plugins as its background service starts: run `opencode service restart` once, when no session is busy.

OpenCode runs an agent's commands in its background service rather than in the pane, so they don't have `LYS_SESSION` and `LYS_PANE`. Lys tells the agent its pane instead, for it to name as the target. For the same reason, `lys report` from an OpenCode agent doesn't reach its pane.

Outside Lys, the hook does nothing.

## What agents can do

Run something beside themselves:

```sh
lys split --down -- npm run dev
lys new -n review -- claude
```

Drive it and read the result:

```sh
lys prompt review "review the changes in src/auth"
lys wait tests --for idle,error --timeout 10m
lys read tests -n 60
```

Run tests beside themselves and read what failed:

```sh
pane=$(lys split --down -- go test ./...)
lys wait "$pane" --exit || lys read "$pane" -n 80
```

Tell you what's going on:

```sh
lys report working "Migrating the database" --progress 40
lys report blocked "Approve the production deploy?"
lys report done "Deployed to staging"
```

A `blocked` report turns the session to *waiting* and notifies you, so agents should use it only when they can't continue without you.

## Remote Control

With **Remote Control** on (the default, in **Settings › Agents**), agents can also drive the app itself: show a session with `lys focus`, run menu actions with `lys do`, or drive a browser pane with `lys browser`. Turn it off with `remote-control = false` to keep agents to their own sessions.

## Environment

Every pane gets:

| Variable       | Value                          |
| -------------- | ------------------------------ |
| `LYS_SESSION` | The id of the pane's session   |
| `LYS_PANE`    | The id of the pane             |

Check `$LYS_PANE` to tell whether a script runs inside Lys.
