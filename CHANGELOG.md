# Changelog

格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### Added
- `mdsync`：Markdown 跨机同步，三方合并、冲突留档、快照历史与回滚
- `sshlink`：三条命令接通两台机器的 SSH，含 `doctor` 自检与 Windows 便携版 OpenSSH 支持

### Fixed
- Windows 单元测试全绿：`RelPath` 兼容无盘符前导斜杠根路径、`sshd` 安装与非管理员引导测试隔离本机 22 端口探测，并启用 CI `windows-latest` 阻塞校验

[Unreleased]: https://github.com/Fuyuumi-asuka/crosslink/commits/main
