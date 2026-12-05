# crosslink

[![CI](https://github.com/Fuyuumi-asuka/crosslink/actions/workflows/ci.yml/badge.svg)](https://github.com/Fuyuumi-asuka/crosslink/actions/workflows/ci.yml)
![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

> **Two machines, one command apart.**  
> 零云端、无中继：三步打通双机 SSH 免密（`sshlink`），三方合并同步你的 Markdown 笔记（`mdsync`）。

- **`sshlink`** — 便携版 sshd 安装、专用公钥写入、config 维护与逐项自检
- **`mdsync`** — 指定 Markdown 文件的内容级三方合并同步，冲突保护留档、支持快照回滚

不需要云盘，不需要中继服务器，不需要登录任何账号。文件只在你指定的两台机器之间经 SSH 端到端加密流动。

---

## 快速开始

### 1. 用 `sshlink` 接通两台机器

```bash
# 1) 在 A 机器生成专用密钥并拿到配对码
sshlink init

# 2) 在 B 机器写入 A 的公钥并确保 sshd 可用（Windows 首次安装 sshd 请用管理员 PowerShell 运行）
sshlink join 'eyJ2IjoxLCJwdWIiOi...'

# 3) 回到 A 机器探测连通并写入 ~/.ssh/config 别名
sshlink connect 192.168.1.20 --as b

# 4) 逐项自检（客户端、密钥权限/ACL、端口、免密登录、sshd 服务）
sshlink doctor --host b
```

全部 `ok` 后即可直接 `ssh b` 进入 B 机器。若对端非默认端口或用户名不同，可在 `connect` 时加上 `--port <端口>` 与 `--user <用户名>`。

### 2. 用 `mdsync` 同步笔记

```bash
# 在任一台机器的工作目录建立一对一映射（生成 .mdsync.toml）
mdsync init b:~/notes/MEMORY.md --file ~/notes/MEMORY.md

# 查看当前差异
mdsync status
#   MEMORY.md    only local changed

# 先预览或直接同步
mdsync sync --dry-run
mdsync sync
```

按间隔后台持续同步：

```bash
mdsync daemon --every 30m
```

---

## 安装

### 方式一：下载预编译二进制（推荐）

从 [Releases](https://github.com/Fuyuumi-asuka/crosslink/releases) 下载对应平台文件，放进 `PATH` 即可直接使用（单文件无运行时依赖，无需安装 Go / Python / Node）：

| 工具 | 平台 | 文件 |
| --- | --- | --- |
| `sshlink` | macOS (Apple Silicon) | `sshlink-darwin-arm64` |
| `sshlink` | macOS (Intel) | `sshlink-darwin-amd64` |
| `sshlink` | Windows (x64) | `sshlink-windows-amd64.exe` |
| `sshlink` | Linux (x64) | `sshlink-linux-amd64` |
| `mdsync` | macOS (Apple Silicon) | `mdsync-darwin-arm64` |
| `mdsync` | macOS (Intel) | `mdsync-darwin-amd64` |
| `mdsync` | Windows (x64) | `mdsync-windows-amd64.exe` |
| `mdsync` | Linux (x64) | `mdsync-linux-amd64` |

### 方式二：从源码编译（需要 Go 1.24+）

```bash
git clone https://github.com/Fuyuumi-asuka/crosslink.git
cd crosslink
go build -o sshlink ./cmd/sshlink
go build -o mdsync ./cmd/mdsync
```

> **Windows 说明**
> - `sshlink join` 装 SSH 服务端时使用带 SHA256 校验的便携版 OpenSSH，绕开 `Add-WindowsCapability` 与 Windows Update；需要管理员权限时会退出（码 `5`）并打印清晰指引，不会静默提权。
> - `mdsync` 在 Windows 上不要求安装 git：未装 git 时历史自动落到本地 `.mdsync/history/` 快照目录，`log` 与 `rollback` 行为一致；连接 Windows 远端时依赖系统自带的 `ssh` 与 `sftp`。

---

## `mdsync` 使用说明

### 常用命令

| 命令 | 作用 |
| --- | --- |
| `mdsync init <host>:<remote> [--file <local>]` | 初始化 `.mdsync.toml` 并绑定一对本地/远端文件 |
| `mdsync status` | 检查两侧与上次同步基线（base）的变更状态 |
| `mdsync sync [--dry-run] [--push] [--pull] [--allow-delete]` | 执行三方合并同步（默认真实执行，`--dry-run` 仅预览） |
| `mdsync log [--limit 10]` | 查看同步与合并历史 |
| `mdsync rollback <rev> [--file <path>]` | 将本地文件回滚到指定历史版本 |
| `mdsync daemon --every 30m` | 按指定间隔循环执行同步 |
| `mdsync clean --conflicts --older-than 30d` | 清理超过指定天数的冲突留档文件 |

全局参数：`-C / --dir <目录>` 指定包含 `.mdsync.toml` 的工作区目录；`--local-remote <目录>` 将远端指向本地目录（便于离线演练或测试）。

### 配置文件

`mdsync init` 会在工作区写入 `.mdsync.toml`：

```toml
[remote]
host = "b"
timeout_seconds = 15
propagate_delete = false

[[files]]
local  = "/Users/me/notes/MEMORY.md"
remote = "C:/Users/me/notes/MEMORY.md"
```

每一条 `[[files]]` 显式绑定一对文件，不做自动发现或按名模糊匹配；`remote` 路径原样交给 `ssh`/`sftp`。

### 同步决策逻辑

每次同步比较三份内容：本地、远端，以及**上次同步成功时的基线**（base）：

| 本地 | 远端 | 动作 |
| --- | --- | --- |
| = base | = base | 跳过 |
| 变了 | = base | 推到远端（远端覆盖前先备份） |
| = base | 变了 | 拉到本地（本地覆盖前先备份） |
| 变了 | 变了 | 内容级三方合并 |
| 一样 | 一样 | 内容已一致，更新 base |

- **合并干净**：两侧同时写回合并结果。
- **合并冲突**：两侧原文件都**不动**，另存 `<8位哈希>-<原文件名>.conflict-<时间戳>.md`，退出码 **`5`**。手工合并完再跑一次 `mdsync sync` 即可。

### 回滚机制

```text
$ mdsync log
a7f458847943 merge MEMORY.md
6d173a47e083 push MEMORY.md
b073ed507274 pull MEMORY.md

$ mdsync rollback 6d173a47e083
rolled back local file(s); remote and base were not changed. This file is marked dirty-rollback.
```

回滚**只改本地**并打上 `dirty-rollback` 标记。之后普通 `mdsync sync` 会拒绝自动覆盖并返回 **`5`**，避免定时任务在你没注意时把回滚冲掉，由你明确二选一：

- `mdsync sync --push`：将回滚后的本地版本推到远端
- `mdsync sync --pull`：放弃本次回滚，拉回远端版本

### 退出码

| 退出码 | 含义 |
| --- | --- |
| `0` | 成功（含无需同步） |
| `1` | 用法或参数错误 |
| `2` | 保留（不占用 shell / diff 常用码） |
| `3` | 传输或连接失败，文件未被改动 |
| `4` | 配置错误 |
| `5` | 需要人工介入：内容冲突、待确认删除或 `dirty-rollback` |

---

## `sshlink` 使用说明

### 常用命令

| 命令 | 作用 |
| --- | --- |
| `sshlink init [--dry-run] [--home <dir>]` | 生成专用密钥 `~/.ssh/sshlink_ed25519`（已存在则复用），打印指纹与配对码 |
| `sshlink join <配对码> [--dry-run] [--home <dir>]` | 检查/安装并启动 sshd，幂等写入对方公钥并配置权限/ACL |
| `sshlink connect <地址> --as <别名> [--port <n>] [--user <name>] [--allow-public] [--dry-run] [--home <dir>]` | 探测免密登录，成功后写入 `~/.ssh/config` 受管配置段 |
| `sshlink doctor [--host <别名>] [--home <dir>]` | 逐项自检：SSH 客户端、专用密钥权限/ACL、端口连通、免密登录、Windows sshd 服务 |
| `sshlink disconnect <别名> [--dry-run] [--home <dir>]` | 仅移除 `~/.ssh/config` 中由本工具写入的配置段 |
| `sshlink unjoin [--dry-run] [--home <dir>]` | 仅移除由本工具写入（带 `sshlink:` 注释）的公钥条目 |

### 退出码与安全边界

- **退出码**：`0` 成功 / `1` 用法错误 / `3` 连接鉴权失败或安装包 SHA256 不匹配 / `4` 配置或权限错误 / `5` 需人工处理（启 sshd 或 Windows 管理员提权）。
- **只碰专用密钥**：仅使用 `~/.ssh/sshlink_ed25519`，绝不读取、覆盖或修改你已有的 `id_rsa` / `id_ed25519`。
- **不改系统账户**：不修改用户密码、不新建账户、不改 `sudoers`、不自动弹 UAC 提权。
- **默认拒绝公网地址**：仅放行私网地址、`100.64.0.0/10`（Tailscale）与 localhost；连接公网地址须显式传入 `--allow-public`。

---

## 常见问题

**Windows 上 `sshlink join` 会卡在安装 OpenSSH 吗？**  
不会走 `Add-WindowsCapability`。它会下载固定版本且带 SHA256 校验的便携版 OpenSSH 解压到 `%ProgramFiles%\OpenSSH` 并注册服务，不依赖 Windows Update。

**两台机器都在 NAT 后面怎么连？**  
先装 Tailscale，再用 tailnet 地址（`100.x.y.z`）运行 `sshlink connect`，无需公网 IP。

**Windows 上用 `mdsync` 必须装 git 吗？**  
不需要。没装 git 时自动用本地快照记录历史；装了 git 则走本地仓库，两者 `log` / `rollback` 行为一致。

**冲突文件会越积越多吗？**  
不会自动删除，避免误丢内容；处理完可手动执行 `mdsync clean --conflicts --older-than 30d` 清理。

**能三台机器同步同一份笔记吗？**  
目前是两两配对。三台及以上建议用星型拓扑：选一台作为中心机，另外几台各自与它同步。

**同步会经过任何第三方云端吗？**  
不会。所有内容只在你配置的两台机器之间通过 SSH 直连传输。

---

## 仓库结构

```text
cmd/
  sshlink/          sshlink 命令行入口
  mdsync/           mdsync 命令行入口
internal/           sshlink 内部实现（cli / doctor / key / authkeys / sshconfig / sshd / paircode / netutil / exitcode）
  mdsync/           mdsync 内部实现（cli / config / sync / state / history / newline / transport / exitcode）
docs/
  ACCEPTANCE.md     macOS ↔ Windows 真机验收记录
```

## 开发与测试

Linux、macOS 与 Windows 三端均已接入 GitHub Actions 阻塞测试：

```bash
go vet ./...
go test ./...
go build ./cmd/...
```

真机双端验收记录见 [docs/ACCEPTANCE.md](docs/ACCEPTANCE.md)，贡献规范见 [CONTRIBUTING.md](CONTRIBUTING.md)，安全边界见 [SECURITY.md](SECURITY.md)。

## License

[MIT](LICENSE)
