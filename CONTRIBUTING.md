# 参与贡献

## 报告问题

用 Issue 模板，附上：

- 版本（`mdsync --version` / `sshlink --version`）
- 平台与版本（macOS 15 / Windows 11 / Linux 内核）
- 复现命令、真实输出、退出码

涉及文件同步的问题，请附上两侧文件的最小内容，**不要附真实笔记原文**，脱敏后用几行样例即可。

## 提交代码

1. Fork 后从 `main` 切分支
2. 改动要有测试；修 bug 先写能复现的失败用例
3. `go test ./...` 与 `go vet ./...` 必须通过
4. 提交信息用祈使句，例如 `fix: keep remote path quoted on Windows sftp`
5. 开 PR，说明改了什么、怎么验证的

## 约定

- 退出码不要占用 shell 常用号（`2` 已被 grep/diff 使用）
- 冲突时两侧文件都不动，只写 `.conflict-` 文件
- 覆盖任何文件之前先备份
- 不在代码里写死路径、地址、凭据
