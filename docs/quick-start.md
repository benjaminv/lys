---
title: Quick Start
description: Install Lys, open a project and start your first agent session.
---

# Quick Start

Install Lys, open a project, and run your first agent in a session that keeps going after you quit.

## Install

Download `Lys-darwin-arm64.app.tar.gz` from the [releases page](https://github.com/benjaminv/lys/releases), open it, and move **Lys.app** into your Applications folder. Lys isn't notarised yet, so clear the download mark once before you open it:

```sh
xattr -dr com.apple.quarantine /Applications/Lys.app
```

The app runs on Apple silicon Macs. To work on a Linux, macOS or Windows machine from it, install the Lys server there: see [Remote](remote.md).

On a Windows machine, sessions run in PowerShell 7 when it is installed, else Windows PowerShell. Lys needs Windows 10 1809 or later, for its pseudo consoles.

### Install the command line tool

Choose **Lys › Install Command Line Tool…** to put `lys` on your `PATH`: a link in `/usr/local/bin` on macOS, in `~/.local/bin` on Linux, and on Windows Lys's `bin` folder added to your user `PATH`, for terminals you open from then on. Run it in any terminal to check:

```sh
lys help
```

Typing `lys` alone in a terminal opens the app.

## Open a project

Press <kbd>⌘</kbd> <kbd>O</kbd> and choose a folder. Lys adds it to the sidebar as a project and opens a session there.

You can also start from the command line. A new session goes into the project that matches its directory:

```sh
cd ~/code/my-app
lys new --focus
```

## Start an agent

Run your agent in the session the way you would in any terminal:

```sh
claude
```

Or give it a session of its own with a name you'll recognize in the sidebar:

```sh
lys new -n fix-login -- claude
```

While the agent works, its session shows as **working**. When it stops to ask you something, it turns to **waiting** and Lys notifies you. Press <kbd>⌘</kbd> <kbd>J</kbd> to jump to it.

## Quit without losing anything

Press <kbd>⌘</kbd> <kbd>Q</kbd>. Your sessions keep running in lysd. Open Lys again and they're all there, with their scrollback.

## Next steps

- [Panes](./panes.md): split a session to run a dev server beside your agent
- [Coding Agents](./agents.md): run `lys skill setup` so agents learn to use Lys
