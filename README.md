# crosslink

Two machines, one command apart.

这个仓库装两个小工具，解决同一件事：**让两台机器真正连上、并共用同一份笔记**。

- **`sshlink`** — 三条命令把两台机器的 SSH 免密接通（装 sshd、配公钥、写 config、自检）
- **`mdsync`** — 在两台机器之间同步指定的 Markdown 文件，内容级三方合并，冲突不丢数据，可回滚

不需要云盘，不需要中继服务器，不需要登录任何账号。文件只在你指定的两台机器之间流动。

---

## 快速开始

### 1. 先接通两台机器

```
# A 机器
sshlink init

# B 机器（用上一步输出的配对码）
sshlink join 'eyJ2IjoxLCJwdWIiOi...'

# 回到 A 机器
sshlink connect 192.168.1.20 --as b
```

完成后 `ssh b` 直接进 B 机器。

### 2. 同步文件

```
# 在任一台机器上，指定哪份文件对应哪份
mdsync init b:~/notes/MEMORY.md --file ~/notes/MEMORY.md

mdsync status
#   MEMORY.md    only local changed

mdsync sync
```

自动跑：

```
mdsync daemon --every 30m
```

---

## 安装

从 [Releases](../../releases) 下载对应平台的文件，解压后放进 `PATH`：

| 工具 | 平台 | 文件 |
|---|---|---|
| sshlink | macOS (Apple Silicon) | `sshlink-darwin-arm64` |
| sshlink | Windows | `sshlink-windows-amd64.exe` |
| sshlink | Linux | `sshlink-linux-amd64` |
| mdsync | macOS (Apple Silicon) | `mdsync-darwin-arm64` |
| mdsync | Windows | `mdsync-windows-amd64.exe` |
| mdsync | Linux | `mdsync-linux-amd64` |

单个可执行文件，不依赖 Go / Python / Node 运行时。

> Windows 上装 SSH 服务端时，`sshlink join` 使用便携版 OpenSSH，绕开 Windows Update，不需要联网安装可选功能。
> `mdsync` 在 Windows 上不要求安装 git：没装时历史落到本地快照目录，`log` 和 `rollback` 照常可用。

---

## mdsync

### 配置

`mdsync init` 会在当前目录写 `.mdsync.toml`：

```toml
[remote]
host = "b"
timeout_seconds = 15
propagate_delete = false

[[files]]
local  = "/Users/me/notes/MEMORY.md"
remote = "C:/Users/me/notes/MEMORY.md"
```

一条 `[[files]]` 对应一对文件，一对一写死，不自动发现、不按文件名匹配。远端路径原样交给 `ssh`。

### 它怎么判断该做什么

每次同步比较三份内容：本地、远端、以及**上次同步成功时的样子**（base）。

| 本地 | 远端 | 动作 |
|---|---|---|
| = base | = base | 跳过 |
| 变了 | = base | 推到远端（远端先备份） |
| = base | 变了 | 拉到本地（本地先备份） |
| 变了 | 变了 | 三方合并 |
| 一样 | 一样 | 一致，更新 base |

**合并干净**：两边都写回合并结果。
**合并冲突**：两边文件都**不动**，另存 `<文件名>.conflict-<时间戳>.md`，退出码 **5**。手工改完再跑一次 `sync`。

### 回滚

```
$ mdsync log
a7f458847943 merge MEMORY.md
6d173a47e083 push MEMORY.md
b073ed507274 pull MEMORY.md

$ mdsync rollback 6d173a47e083
rolled back local file(s); remote and base were not changed. This file is marked dirty-rollback.
```

回滚**只改本地**，并标记 `dirty-rollback`。之后普通 `sync` 拒绝改动并返回 5，逼你明确选择：

- `sync --push`：把回滚后的内容推上去
- `sync --pull`：放弃回滚，拉回远端内容

这样定时任务不会在你没注意时把回滚撤销掉。

### 退出码

| 码 | 含义 |
|---|---|
| 0 | 成功（含无事可做） |
| 1 | 用法错误 |
| 2 | 保留 |
| 3 | 传输失败，文件未被改动 |
| 4 | 配置错误 |
| 5 | 需要人处理：冲突，或回滚待确认 |

---

## sshlink

| 命令 | 作用 |
|---|---|
| `sshlink init` | 生成本工具专用密钥 `~/.ssh/sshlink_ed25519`（已存在则复用），输出配对码 |
| `sshlink join <配对码>` | 装并启动 sshd，写入对方公钥，打印本机连接信息 |
| `sshlink connect <地址> --as <别名>` | 探测免密登录，成功后写入 `~/.ssh/config` 别名 |
| `sshlink doctor [--host b]` | 逐项自检：客户端、密钥权限、端口、登录、Windows 服务与 ACL |
| `sshlink disconnect <别名>` | 删掉 config 里由本工具写入的那一段 |
| `sshlink unjoin` | 只移除本工具加过的公钥 |

**安全边界**

- 只管理自己的密钥，不碰你已有的 `id_rsa` / `id_ed25519`
- 不改账户密码、不建用户
- 只接受私网地址、`100.64.0.0/10`（Tailscale）与 localhost；公网地址需显式 `--allow-public`
- 需要管理员权限时打印指引并返回 5，不自动提权

---

## 常见问题

**Windows 上 `sshlink join` 会卡在安装 OpenSSH 吗？**
不会走 `Add-WindowsCapability`。它下载便携版 OpenSSH 解压到 `%ProgramFiles%\OpenSSH` 再注册服务，不依赖 Windows Update。

**两台机器都在 NAT 后面？**
先装 Tailscale，再用 tailnet 地址（`100.x.y.z`）跑 `sshlink connect`。本工具不要求公网 IP。

**Windows 上 mdsync 需要装 git 吗？**
不需要。没装 git 时用本地快照存历史；装了则用 git，`log` / `rollback` 行为一致。

**冲突文件会越来越多吗？**
不会自动删。它是给人看的信号，清理请手动：`mdsync clean --conflicts --older-than 30d`。

**能三台机器同步同一份文件吗？**
目前一对一配对。三台请用星型：选一台当中心，另外两台各自与它同步。

**同步会经过云端吗？**
不会。数据只走两台机器之间的 SSH，端到端加密。

---

## 仓库结构

```
cmd/sshlink/       SSH 一键接通
cmd/mdsync/        Markdown 跨机同步
internal/sshx/     共用的 ssh 调用封装
internal/link/     sshd 安装、公钥、ssh config
internal/sync/     三方合并与同步逻辑
```

## 开发

```
go test ./...
go build ./cmd/...
```

## License

MIT
