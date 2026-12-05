# 验收记录

Windows 二进制的行为以真机验收为准，不以交叉编译或单元测试代替。

## sshlink 0.1.0（2026-12-05）

环境：macOS（M6）↔ Windows 11（无 git，sshd 已在运行）

| 步骤 | 结果 |
|---|---|
| `sshlink init`（隔离 home） | 生成密钥 0600，重复执行复用同一指纹 |
| Windows `sshlink join`（管理员） | 退出 0；公钥幂等写入 `administrators_authorized_keys`；ACL 修正；检测到 sshd 运行中则跳过启动 |
| `sshlink connect`（经中继 6000） | 退出 0；写出 `# begin sshlink` 配置段；`IdentityFile` 在 `--home` 下为绝对路径 |
| `ssh -F <config> <alias> hostname` | 返回 `Mutsumi` |
| `sshlink doctor --host <alias>` | 五项 ok，退出 0 |
| `sshlink disconnect` | 移除配置段，与原文件逐字节一致 |
| `sshlink unjoin` | 只移除带 `sshlink:` 注释的公钥 |

已知问题：`doctor` 在 join 完成后立刻运行时，偶发一次 `Connection closed`，重试即恢复。

## mdsync 0.1.2（2026-12-05）

同为 macOS ↔ Windows 双平台实跑：`init`、推送、拉取、三方合并、冲突（退出 5、两侧不动、生成 `.conflict-`）、`log`、`rollback`、回滚后 `sync` 返回 5。Windows 未安装 git 也能完整走完。

> 注：Windows 单元测试（含 `internal/mdsync/state` 根路径兼容与 `internal/sshd` 端口探测隔离）已全部修复并通过，GitHub Actions 的 `windows-latest` 测试腿现已与 Linux / macOS 一起作为阻塞项运行。
