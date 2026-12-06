## 变更内容

<!-- 说明用户可见的行为变化和实现原因。 -->

## 验证

- [ ] Go 代码已执行 `gofmt`
- [ ] `node --check web/static/app.js` 通过
- [ ] `go vet ./...` 通过
- [ ] `go test -race -count=1 ./...` 通过
- [ ] `make build` 通过
- [ ] 必要时已在浏览器中验证相关流程

## 安全检查

- [ ] 未提交 `.env`、`.env.local`、`var/`、`build/`、日志或数据库备份
- [ ] 没有新增真实凭据、内部地址或客户数据
- [ ] 涉及 Docker、路径、挂载、权限或认证的改动已说明风险
- [ ] 安全问题没有通过公开 issue 或 PR 细节暴露

## 关联 issue

<!-- 例如：Closes #123 -->
