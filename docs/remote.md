---
title: Remote Hosts
description: Run sessions on a Linux box, a cloud VM or another computer, and see them in the same sidebar as your local ones.
---

# Remote Hosts

Lys can show sessions that run on other machines, such as a Linux dev box, a cloud VM, a Mac mini under your desk or a WSL distribution, in the same window as your local ones. They get the same sidebar, statuses, notifications and `lys` command. Each machine runs its own lysd, so closing your laptop or quitting Lys leaves remote agents running, as it does locally.

## Quick start

A host is any machine with Lys on it. It can be another computer where you already use the Lys app, or a server that has no display.

### A computer with the Lys app

The app needs nothing installed beside it: its own lysd serves as the host. Pick how your other machines reach it:

- **Over Tailscale.** In the app on the host, turn on **Settings › Hosts › Let other machines connect**. It shows the address to add elsewhere, such as `http://studio.tail1234.ts.net:7373`. See [Tailscale](#tailscale).
- **Over SSH.** If the computer takes SSH logins (on a Mac, **System Settings › General › Sharing › Remote Login**), add it by the address you'd give `ssh`. Lys finds the app there on its own.

Sessions on the host keep running while its app is closed, as they do on your own computer.

### A server

On a Linux box, a cloud VM or any machine without the app, install the server build of Lys. It needs no root or administrator, no display and no GTK. On Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/benjaminv/lys/lys-v2/scripts/install-server.sh | sh
```

On Windows, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/benjaminv/lys/lys-v2/scripts/install-server.ps1 | iex
```

### Adding the host

On your computer, open **Settings › Hosts**, type the host's address, such as `me@devbox` for SSH or the address the host's app showed, and press **Add**. The host's projects appear in the sidebar with yours, each tagged with the host's name.

The same from the command line:

```sh
lys hosts add devbox me@devbox
lys -H devbox new -n review -- claude
```

::: tip
If Lys isn't installed on a host you add, the sidebar says so and offers **Install Lys…**, which runs the script above on the host over SSH.
:::

## How Lys reaches a host

An address says how to reach a host. Lys takes the same address in Settings, in the configuration file and after `lys -H`.

| Address | How |
| --- | --- |
| `devbox`, `me@devbox`, `me@devbox:2222`, `ssh://me@devbox` | SSH, with your `~/.ssh/config`, keys and agent |
| `wsl://Ubuntu`, `wsl://` | A WSL distribution of this Windows PC, through `wsl.exe` |
| `http://devbox:7373` | lysd's listener on a tailnet address (see [Tailscale](#tailscale)) |
| `https://devbox.tail1234.ts.net` | lysd behind Tailscale Serve |

Lys opens one connection per host and carries everything over it: the sidebar's state, every pane you look at, and the CLI's commands. The connection is compressed, and a heartbeat notices a dead link within seconds. When a link drops, as when a laptop sleeps, the host's sessions stay in the sidebar, faded, and Lys reconnects on its own, waiting longer between tries up to a minute.

### SSH

Over SSH, Lys runs `lys __bridge` on the host, which starts lysd there if it isn't running and passes the connection to it. There is nothing to set up on the host beyond Lys itself, the app or the server build, and nothing listens on the network.

Lys never prompts for anything over SSH, as there's no one to answer in the app:

- **Keys with a passphrase** need your SSH agent. Lys uses the agent your shell sets in `SSH_AUTH_SOCK`, as 1Password's, as `ssh` in a terminal does.
- **A host you haven't connected to before** needs its key trusted first. Run `ssh me@devbox` once in a terminal.
- **Password logins** aren't supported. Use a key.

Lys looks for `lys` on the host in `~/.local/bin` (on Windows, `%LOCALAPPDATA%\Programs\lys-server`), the desktop app and its command line tool, and your `PATH`. If yours is elsewhere, name it in the address: `me@devbox?lys=/opt/lys/lys`, or on Windows `me@pc?lys=C:/lys/lys.exe`.

### Windows hosts

Lys reaches a Windows machine over SSH, so turn on its OpenSSH Server first (**Settings › System › Optional features**, as an administrator). Lys works with the server's default shell, cmd, and with PowerShell. It finds out which one the first time it connects, which costs that connection a moment.

The install script runs lysd as a task of yours in Task Scheduler, which starts it as you log on to the machine, in your session. While no one is logged on, lysd starts as Lys connects and keeps running after the connection ends. A lysd started that way runs without your Windows password, as programs do over SSH with a key, so programs in its sessions can't reach network shares or the credentials Windows keeps for you. Log on to the machine once, or restart lysd after you do, to run them with your full account.

### WSL

On Windows, `wsl://Ubuntu` reaches the Lys installed in that WSL distribution, as SSH would. `wsl://` is the default distribution. If Lys isn't installed there, Lys offers to install it, as it does over SSH.

WSL may stop a distribution a while after its last program started from Windows ends, and lysd with it. Keep agents running by keeping the distribution up, for example with [systemd enabled](https://learn.microsoft.com/windows/wsl/systemd) and `lys daemon install-service` inside it.

### Tailscale

lysd can also listen on your tailnet, so that it needs no SSH at all. Tailscale tells lysd who connects, and by default only the Tailscale user who owns the machine gets in. On a host with the app, turn on **Settings › Hosts › Let other machines connect**, which shows the address to add elsewhere. On a server, or to set it by hand, add this to the configuration on the host:

```ini
# ~/.config/lys/config on the host
listen = tailnet://:7373
```

Then add the host as `http://devbox:7373`. The connection is plain HTTP, which WireGuard encrypts between tailnet devices.

To serve it over HTTPS with Tailscale's certificate instead, let lysd listen on a socket and point Tailscale Serve at it:

```ini
listen = tailnet-serve://
```

```sh
tailscale serve --bg --https=443 unix:$HOME/.config/lys/serve.sock
```

Then add the host as `https://devbox.tail1234.ts.net`. The socket is `serve.sock` in Lys's data folder: `~/.config/lys` on Linux, `~/Library/Application Support/lys` on macOS.

To let others in besides the owner, list them with `listen-allow`: a tailnet login, `tag:ci` for tagged devices, or `*` for anyone on the tailnet. A tagged machine has no owner, so only `listen-allow` lets anyone in to it. Tailscale Serve doesn't tell lysd who tagged devices are: they connect to a `tailnet://` listener.

```ini
listen-allow = alice@example.com
listen-allow = tag:ci
```

lysd follows `listen` and `listen-allow` as they change, and a listener turned off drops the connections it took. A `tailnet-serve://` listener added while lysd runs waits for `lys daemon restart`. lysd listens only when the configuration asks, and only on Tailscale. It refuses requests from web browsers, so a web page you visit can't reach it. Funnel's requests from the internet never get in. To keep it listening with the machine, run it as a service (below).

## Running lysd as a service

A host with the app starts lysd as the app opens, or as Lys connects over SSH. On a server, run lysd as a service of your own, so that it starts with the machine and keeps your sessions running while no one is logged in. The install scripts do this for you. On a Mac, the service is a launchd agent, which runs while you're logged in to the Mac, so keep a session logged in there; the script installs it when you are. On Windows, it's a Task Scheduler task, which starts lysd as you log on.

```sh
lys daemon install-service      # a systemd user unit, a launchd agent on macOS, a task on Windows
lys daemon status               # how it runs, and where it listens
lys daemon uninstall-service
```

On Linux this first enables lingering (`loginctl enable-linger`), which keeps your services running after you log out. Without it, a service would stop as your last SSH session ends, which a lysd started on demand outlives, so `install-service` refuses to go on without it. If your system asks an administrator for lingering, ask them to run `sudo loginctl enable-linger <you>`, or install the service anyway with `--no-linger`.

`lys daemon serve` runs lysd in the foreground and logs to its standard error, for a service manager of your own. It never exits for being idle. `--listen` takes the place of the configuration's `listen` keys.

## Working on a host

- **The sidebar.** It lists projects, yours first, then each host's in the order of **Settings › Hosts**. A host's projects carry its name after theirs, as `api` `devbox`, so the same repository on two machines sits side by side. A host gets a row of its own only when it needs you: when Lys can't reach it, wants updating, or isn't installed there. A host with no sessions doesn't show; start one there with Open Project. Right-click one of a host's projects for the host's menu: reconnect, restart lysd, update Lys, its color, its settings.
- **Colors.** Each host has a color, picked from its name: its tag in the sidebar and its name in a pane's header wear it, so a remote pane is plain to see. Pick another from the host's menu, **Color**, or with `color=` after its address (`host = devbox=me@devbox color=teal`).
- **New sessions.** <kbd>⌘</kbd> <kbd>T</kbd> and **New Session** start a session on the host of the session you're looking at. A project's **+** starts one in it, on its machine.
- **Open Project.** With hosts added, <kbd>⌘</kbd> <kbd>O</kbd> lists folders in Lys instead of your computer's dialog, starting on the machine of the session you're looking at; the switch at its top lists another's. Type to filter, or type a path such as `~/code`. <kbd>↩</kbd> goes into a folder, and <kbd>⌘</kbd> <kbd>↩</kbd> or **Open** opens it as a project.
- **Paths.** <kbd>⌘</kbd>-clicking a file path in a remote pane opens the file in the host's `$EDITOR`, in a pane below. A folder opens in a new session there. Lys never opens a file of your computer that happens to have the same path. Hovering an image's path, or a `file://` hyperlink to one, with <kbd>⌘</kbd> previews the host's image.
- **Pasting images and files.** Pasting an image or files into a remote pane copies them to a private temporary folder on the host and pastes their paths there, so agents that read image paths, such as Claude Code, keep working. Dragging files onto a remote pane still pastes your computer's paths.
- **Agents.** Inside a remote pane, `lys` talks to that host's lysd, so the agent skill works there unchanged. Run `lys skill setup` on the host.
- **Notifications.** A host's notifications and the window's title carry the host's name, so a remote program can't pass for a local one.

### Remote Control

`lys focus`, `lys do` and `lys browser` let a program drive the app. For a host, that's code on another machine driving your computer's window, so it's off by default. Turn it on per host in **Settings › Hosts**, or with `remote-control` after the address:

```ini
host = devbox=me@devbox remote-control
```

### Settings

Appearance, keyboard and notifications are the app's. A host's shell, `env`, scrollback and session restore come from the configuration on that host, since lysd reads them there. Run `lys config edit` on the host to change them.

## Versions and updates

The app and a host can run different versions of Lys. When the host runs an older release than the app, its first project in the sidebar shows **Update**. It downloads the app's version of Lys onto the host, checks it against the key Lys's own updates are signed with, for that version and platform, and then restarts lysd there. Restarting starts the host's sessions again where they were, with their history, and the programs running in them end, so Lys asks first.

- Lys updates a host only when you ask, never on a reconnect, and never back to an older version.
- When the host runs a newer Lys than the app, update the app instead (**Settings › General**).
- Lys updates an install of its install scripts. If you installed Lys on the host another way, update it the way you installed it.
- A host running the Lys desktop app takes updates from your other machines once you let it: on that computer, turn on **Settings › Hosts › Let them update Lys here** (`remote-updates = true`). The app there then updates to the newest release, relaunches, and restarts lysd. Until then, update it on that computer.

From the command line:

```sh
lys -H devbox version           # this lys's version, and the host's
lys -H devbox daemon status
lys -H devbox daemon update     # to this lys's version
lys -H devbox daemon restart
lys daemon update               # on the host, to the latest release
lys daemon update 2.1.0         # on the host, to a version, older ones too
```

## The command line

`-H` (or `--host`), before the command, points a command that acts on sessions at a host's lysd. It takes a host's name, an address, or `local` for this machine. `$LYS_HOST` does the same, except inside a pane, where `lys` acts on the pane's own machine. Commands of this machine alone, such as `lys config` and `lys hook`, ignore `$LYS_HOST`.

```sh
lys hosts                       # the hosts you added (--json for JSON)
lys hosts add build ci@build.lab --remote-control
lys hosts check build           # connect, and say how it went; a name or an address
lys hosts install build         # install Lys there, over SSH or WSL
lys hosts remove build
lys ls --all                    # the sessions here and on every host
lys -H build ls
lys -H build prompt review "run the tests and fix them"
lys clients                     # who is connected to this machine's lysd
```

The app and the CLI share one list of hosts, the configuration's `host` keys:

```ini
host = devbox=me@devbox
host = build=ssh://ci@build.lab:2222 remote-control
host = ubuntu=wsl://Ubuntu
```

| Variable | What it does |
| --- | --- |
| `LYS_HOST` | The host commands act on, as `-H` |
| `LYS_SSH` | The `ssh` program Lys runs, in place of the one on your `PATH` |
| `LYS_RELEASES` | A mirror of Lys's releases, for the install scripts and `lys daemon update` |

## Security

- **A connection can do anything its account can,** including starting programs, as a local one can. Over SSH it's your own account, as SSH logs you in. Over Tailscale, only who the machine's owner lets in.
- **The socket is yours alone.** lysd's socket is created readable by its user only, and lysd refuses connections from other users' processes.
- **Updates are signed.** The server build updates itself only from archives signed with the key of Lys's releases.
- `lys clients` lists who is connected to a lysd, with how they came: `uid 501 over unix`, `me from 10.0.0.5 over ssh`, `alice@example.com over tailnet`.

## Limits

- The server build is for Linux, with glibc 2.28 or later, macOS and Windows 10 (1809) or later, on x86-64 and ARM64. A machine with the Lys app needs no server build. On a Linux host with an older glibc, install-server.sh says so and installs nothing.
- Dragging files onto a remote pane pastes your computer's paths. Paste them instead.
- One host has one account. Login servers, where several people reach their own accounts on one machine, are planned.
