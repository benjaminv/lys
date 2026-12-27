---
title: 快速开始
description: 安装 Lys，打开项目，启动你的第一个智能体会话。
---

# 快速开始

安装 Lys，打开一个项目，然后在会话中运行你的第一个智能体——即使退出应用，它也会继续运行。

## 安装

从[发布页面](https://github.com/benjaminv/lys/releases)下载 `Lys-darwin-arm64.app.tar.gz`，打开后将 **Lys.app** 移入“应用程序”文件夹。Lys 尚未经过公证，首次打开前请先清除一次下载标记：

```sh
xattr -dr com.apple.quarantine /Applications/Lys.app
```

应用运行在 Apple 芯片的 Mac 上。如需在 Linux、macOS 或 Windows 机器上工作，请在那台机器上安装 Lys 服务器：参见[远程](remote.md)。

在 Windows 机器上，如果装有 PowerShell 7，会话使用它，否则使用 Windows PowerShell。由于依赖伪控制台，Lys 需要 Windows 10 1809 或更高版本。

### 安装命令行工具

选择 **Lys › 安装命令行工具…**，将 `lys` 加入 `PATH`：在 macOS 上是 `/usr/local/bin` 中的一个链接，在 Linux 上是 `~/.local/bin` 中的链接，在 Windows 上则会把 Lys 的 `bin` 文件夹加入用户 `PATH`，之后新打开的终端即可使用。在任意终端中运行以下命令检查：

```sh
lys help
```

在终端中单独输入 `lys` 会打开应用。

## 打开项目

按 <kbd>⌘</kbd> <kbd>O</kbd> 并选择一个文件夹。Lys 会将其作为项目添加到边栏，并在其中打开一个会话。

你也可以从命令行开始。新会话会归入与其目录匹配的项目：

```sh
cd ~/code/my-app
lys new --focus
```

## 启动智能体

像在任何终端中一样，在会话里运行你的智能体：

```sh
claude
```

或者给它一个单独的会话，并起一个你在边栏中一眼能认出的名字：

```sh
lys new -n fix-login -- claude
```

智能体工作时，会话显示为**工作中**。当它停下来向你提问时，会变为**等待中**，同时 Lys 会通知你。按 <kbd>⌘</kbd> <kbd>J</kbd> 即可跳转过去。

## 退出也不丢失任何内容

按 <kbd>⌘</kbd> <kbd>Q</kbd>。你的会话会继续在 lysd 中运行。再次打开 Lys，它们都还在，回滚缓冲也完好无损。

## 下一步

- [窗格](./panes.md)：拆分会话，在智能体旁边运行开发服务器
- [编程智能体](./agents.md)：运行 `lys skill setup`，让智能体学会使用 Lys
