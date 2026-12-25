# 安全策略

WakeHub 能唤醒/关闭局域网设备，并提供 SSH 终端，请认真对待它的暴露面。

## 报告漏洞

请**不要**在公开 Issue 里贴漏洞细节。通过 GitHub 仓库的
**Security → Report a vulnerability**（私密安全公告）提交，写明：影响版本、复现步骤、影响范围。
我会尽快确认，修复后在 CHANGELOG 中致谢（如你愿意署名）。

## 部署建议（摘要，完整版见 [docs/security.md](docs/security.md)）

- 不要把 WakeHub 直接暴露到公网；放在 VPN / 内网后，或前面加带 TLS 的反向代理。
- 反代后务必配置 `WAKEHUB_TRUSTED_PROXIES`，否则所有用户共用代理 IP，登录限流会误伤。
- 用 `install.sh` 生成随机的 `WAKEHUB_SECRET_KEY`、管理员密码与 Agent 入网令牌；服务端拒绝使用占位值或过短的密钥启动。
- 定期备份数据目录，并连同 `.secret_key` 一起妥善保管：丢了它，库里已保存的 SSH 密码无法解密。
