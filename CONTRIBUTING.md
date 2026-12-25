# 贡献指南

## 本地开发

```bash
# 后端
go vet ./... && go test ./...

# 前端
cd web && npm ci && npm run typecheck && npm test && npm run build
```

提交前请确认：`gofmt -l .` 无输出，前后端测试与类型检查全部通过。CI 还会跑
`govulncheck` 与 `go mod tidy` 差异检查。

## 约定

- 版本号同时存在于 `internal/api/router.go`（serverVersion）、`internal/agent/client.go`
  （agentVersion）与 `web/package.json`；发布 tag 时 CI 会校验三者一致。
- 改动用户可见行为请在 `CHANGELOG.md` 记一条。
- 安全相关问题请走 [SECURITY.md](SECURITY.md)，不要公开提 Issue。
