# 安全策略

## 报告漏洞

请不要公开开 Issue。请通过 GitHub 仓库的私密漏洞报告功能（`Security → Advisories → Report a vulnerability`）提交。

请包含：影响版本、复现步骤、可能的影响面。

## 设计上的边界

- `sshlink` 只管理 `~/.ssh/sshlink_ed25519`，不读取也不修改用户已有的密钥
- 不修改账户密码、不创建用户、不改 `sudoers`
- 默认拒绝公网地址，仅允许私网、Tailscale 网段与 localhost
- 需要管理员权限时退出并打印指引，不自动提权
- 任何覆盖操作前先备份；冲突时两侧文件都不改动

## 不在范围内

- 已经能物理接触机器、或拥有该机器 root/管理员权限的攻击者
- 用户手动执行 `--allow-public` 后暴露到公网带来的风险
- 第三方 SSH 服务端自身的漏洞
