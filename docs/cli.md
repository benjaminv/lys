---
title: Command Line
description: Drive Lys sessions and panes from a shell or a script with the lys CLI.
---

# Command Line

The `lys` command drives sessions from any shell: yours, a script's or an agent's. Install it with **Lys › Install Command Line Tool…**.

## Targets

Most commands take a **target**: a session or a pane. A target can be:

- an id, or any unique prefix of it
- a session's name
- a session, which stands for its focused pane

Inside Lys, `$LYS_SESSION` and `$LYS_PANE` name the session and pane a command runs in, and they're the default target.

## Sessions and panes

```sh
lys ls                          # every session and its panes
lys new -n api -d ~/code/api    # start a session, print its id
lys new -- npm run dev          # start one running a command
lys split --down -- npm test    # a pane beside this one
lys split --url localhost:3000  # a browser pane showing a page
lys rename api backend          # rename a session
lys focus backend               # show it in the app
lys close backend               # end a session (or, given a pane, the pane)
lys close fix-login --remove-worktree   # and remove its own worktree
lys restart <pane>              # start an exited pane's shell again
```

`lys new` options:

| Flag                        | Meaning                                         |
| --------------------------- | ----------------------------------------------- |
| `-p`, `--project <name\|id>` | The project to put it in (default: by directory) |
| `-n`, `--name <name>`       | Name the session                                |
| `-d`, `--dir <dir>`         | Start it there (default: the current directory) |
| `-f`, `--focus`             | Show it in the app                              |
| `-w`, `--wait`              | Wait for its command to end, and exit with its status |
| `-t`, `--timeout <dur>`     | With `--wait`, how long to wait (default: no limit) |
| `-u`, `--url <url>`         | Open a browser showing the page instead of a shell |
| `--worktree <branch>`       | Start it in a git worktree of its own, on a new branch ([more](./changes.md#sessions-in-their-own-worktree)) |
| `--base <ref>`              | The branch the worktree's starts from (default: the default branch) |
| `--json`                    | Print the session as JSON |

## Typing and reading

```sh
lys send api "npm run migrate" --enter   # type text, then press Enter
lys send api -e 'y\n'                    # interpret \n \r \t \e \xHH escapes
lys key api ctrl+c                       # press keys
lys read api -n 40                       # the last 40 lines on screen
lys read api -a                          # the screen with its scrollback
```

`lys key` understands `enter`, `tab`, `escape`, `up`, `down`, `left`, `right`, `backspace`, and modifiers such as `ctrl+c` or `ctrl+d`.

## Waiting

```sh
lys wait api                             # until it stops working
lys wait api --for waiting,error --timeout 10m
lys prompt review "summarize the diff"   # send + Enter, wait, print the screen
```

`lys wait` prints the pane's status when it returns. `lys prompt` sends text and Enter, waits until the pane stops working, then prints its screen. It's the quickest way to ask another agent something.

### Waiting for a command

A command such as `make test` doesn't show as *working*, so to wait for one to finish, start it with `--wait`. `lys` then exits with the command's own status:

```sh
if lys split --down --wait -- make test; then
  echo "tests passed"
fi
```

`lys wait --exit` does the same for a pane that is already running a command it started with:

```sh
pane=$(lys split --down -- go test ./...)
# … do other things …
lys wait "$pane" --exit --timeout 10m
echo "go test exited with $?"
```

The pane stays open after the command, with its output, so you can `lys read` it. Waiting for a command doesn't work with `cmd` as the shell, which can't tell when one ends.

## Watching

`lys events` prints what happens to sessions and panes as it happens, one line per event, until you stop it. A script can follow every agent at once this way, without polling `lys status`.

```sh
lys events                               # every session
lys events api                           # one session, or one pane
lys events -p lys                       # one project's sessions
lys events --for waiting,error           # only panes going to these statuses
lys events --json | jq -r .name          # one JSON object per line
lys events --for waiting --once          # exit after the first one
```

```
12:04:31  api x78n9ss  working → waiting  Allow Bash: rm -rf dist?
12:04:40  api  renamed api → backend
```

| Event | When | Fields |
| --- | --- | --- |
| `pane.status` | A pane's status changes | `pane`, `from`, `to`, `message`, `kind`, `agent`; `exitCode` when it goes to exited |
| `command.exited` | The command a pane started with ends, and its shell goes on | `pane`, `exitCode` |
| `pane.created`, `pane.closed` | A pane starts or closes | `pane` |
| `session.created`, `session.closed` | A session starts or closes | |
| `session.renamed` | A session's name changes | `from`, `to` |
| `session.moved` | A session moves to another project | `from`, `to`, the projects' ids |
| `notice` | A program in a session sends a desktop notification | `pane`, `title`, `body` |

With `--json`, every event also has `event`, `time` (unix ms), `session`, `project` and `name`, the session's name as the sidebar shows it.

`lys events` reports what changes from now on: for what is there already, use `lys ls --json`. Given a target, it stops when the target closes. `--once` exits after the first event that matches, with `1` if the target closes first or `--timeout` passes. lysd sends its state when it settles, so a status that lasts only a moment, such as a blip of working, may not show.

## Browsing

`lys browser` drives a browser pane's page the way `lys send` and `lys read` drive a terminal: it clicks, types, reads the page and takes pictures of it. Its target is a browser pane, or a session, for its browser. With no target, it drives the browser of the session it runs in.

```sh
lys split --url localhost:3000            # open the page, print the pane's id
lys browser open localhost:3000/todos     # go to a page, and wait for it to load
lys browser snapshot                      # what's on the page, each element with a ref
lys browser type --ref e3 "Buy milk" --enter
lys browser click --ref e5
lys browser wait '.todo-list li'          # until an element shows
lys browser wait --text "1 item left"     # until the text shows
lys browser text                          # the page's text
lys browser text h1                       # an element's
lys browser click 'button[type=submit]'
lys browser screenshot -o page.png
lys browser eval 'document.title'
```

| Command                         | What it does |
| ------------------------------- | ------------ |
| `open <url>`                    | Go to a page, and wait for it to load |
| `back`, `forward`, `reload`     | Go back or forward, or load the page again, and wait for it |
| `text [selector]`               | Print the page's visible text, or the first matching element's |
| `html [selector]`               | Print the page's HTML, or the element's |
| `snapshot [selector]`           | Print what the page shows as a tree of roles and names (`button "Add"`, `textbox "Email"`), each element with a ref, or the element's part of it |
| `click <selector>`              | Click the element, as a mouse does |
| `type <selector> <text…>`       | Type text into a field, in place of what it holds; `--enter` presses Enter after it, which submits its form |
| `wait [selector] [--text text]` | Wait until the element shows, or the text does; with neither, until the page loads |
| `eval <js…>`                    | Run JavaScript in the page and print its value: a string as it is, anything else as JSON |
| `screenshot [-o file.png]`      | Save a picture of the page, and print where; `-o -` writes it to stdout |
| `cookies save [file]`           | Save the browser's cookies to a file, or print them; `--domain` keeps a site's |
| `cookies load <file>`           | Load cookies from a file; `--domain` loads a site's |

Selectors are CSS selectors; quote them in the shell. Anywhere a command takes a selector, `--ref` takes a ref from `snapshot` in its place: `lys browser click --ref e5`. An element keeps its ref until the page goes to another, and a ref whose element is gone fails rather than guess another. Commands that need an element wait for it to appear, and `--timeout` (default `10s`) sets how long they, and the page loads, may take. `type` and `eval` take `-` for text from stdin.

Clicking and typing send the events a real mouse and keyboard would, so pages built with React and other frameworks see them. Every command works on any browser pane, shown or not: a screenshot of a pane not on screen takes no focus from what you are doing.

Browser panes share their cookies, and keep them when Lys restarts. `cookies` saves them in Playwright's storage state, as JSON, or for a file named `.txt`, as a Netscape `cookies.txt`, which curl and browser extensions write; `load` reads either. Cookies sign you in to sites: share their file only with what you'd trust with your logins. They stay on this machine, so programs on a host can't save or load them.

Like `lys do`, `lys browser` needs Remote Control, in **Settings › Agents**, and the app to be open.

## Past conversations

```sh
lys history                     # agents' conversations panes ran, the last to run first
lys history -p lys -n 50       # one project's, up to 50
lys history login --json        # those matching "login", as JSON
lys resume 13b9                 # resume one: its id, a prefix of it, or its name
lys resume fix-login -f         # and show it in the app
```

`lys resume` starts a session that resumes the conversation, in its directory and project, and prints the session's id. A conversation a pane still runs gives that session instead. See [Past conversations](./sessions.md#past-conversations).

## Status

```sh
lys status api --json                    # status, program, directory
lys report working "Running migrations"  # report your own status
lys notify "Need your input"             # flag this pane as needing you
```

See [Status & Notifications](./status.md) for the states.

## Changes

```sh
lys diff                                 # the pane's uncommitted changes, as git diff prints them
lys diff --turn                          # what its agent changed in its last turn
lys diff review --branch                 # since the default branch
```

See [Changes](./changes.md).

## Configuration and setup

```sh
lys config path                 # where the configuration file is
lys config show                 # every key with its value
lys config show --defaults      # every key as lys comes
lys config edit                 # open it in $VISUAL or $EDITOR
lys config check                # report unknown keys and bad values, and agents.toml's
lys projects                    # list projects, in the sidebar's order
lys projects move <project> top # move one: top, bottom, up, down or a position (1 is the top)
lys skill setup                 # teach coding agents to use lys
lys daemon status|stop|restart  # manage lysd
lys daemon install-service      # run lysd with the machine (systemd, launchd, Task Scheduler)
lys daemon serve                # run lysd in the foreground, for a service manager
lys clients                     # who is connected to lysd
```

## Other machines

`-H <host>` before the command, or `$LYS_HOST`, points a command that acts on sessions at lysd on another machine: a host you added, or an address such as `me@devbox` or `wsl://Ubuntu`. See [Remote Hosts](./remote.md).

```sh
lys hosts                       # the hosts you added
lys hosts add devbox me@devbox  # add one, which the app shows too
lys hosts check devbox          # connect, and say how it went
lys hosts install devbox        # install Lys there, over SSH
lys ls --all                    # the sessions here and on every host
lys -H devbox ls
lys -H devbox new -n review -- claude
lys -H devbox daemon update     # update Lys there to this one's version
```

Inside a pane, `lys` talks to the lysd of the machine the pane runs on, wherever the app is.

`lys ls --all` asks every host at once and lists each one's sessions under the name `-H` takes, `local` for this machine. A host out of reach says why in place of its sessions. With `--json`, it prints a list of `{host, addr, error, sessions}`.

## Running app actions

`lys do` runs the app's actions that Remote Control allows — most of the ones its menus have; the app-only ones (find, close, open location among them) are not remote. `lys actions` lists the ones it takes. It needs Remote Control, which is on by default in **Settings › Agents**.

```sh
lys actions                     # list them
lys do pane.split.right
lys do pane.browser url=localhost:3000
lys do sidebar.toggle
```

## Exit status

| Code | Meaning                              |
| ---- | ------------------------------------ |
| `0`  | OK                                   |
| `1`  | Failed                               |
| `2`  | Bad usage                            |
| `3`  | No such target, or an ambiguous one  |
| `4`  | lysd is unreachable                 |

Commands that wait for a program, `lys wait --exit` and `--wait`, exit with the program's status instead, as does `lys wait` when the pane's shell exits with an error. A wait that times out exits with `1`.

Add `--json` to `ls`, `status`, `projects`, `new`, `split`, `wait`, `events`, `history`, `resume`, `hosts` and `clients` for machine-readable output.
