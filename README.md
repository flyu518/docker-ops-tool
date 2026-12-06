# Docker Ops Tool

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

单机测试环境的 Docker 项目运维台。Go + Gin + Cobra 后端，Vue 3 + Element Plus + xterm.js 静态前端，使用 MySQL 持久化项目、用户、任务和审计。

> [!WARNING]
> 本项目可以直接操作宿主机 Docker，权限等价于宿主机高权限运维账号。不要把 Web 服务直接暴露到公网；请只绑定内网或 VPN，并阅读 [SECURITY.md](SECURITY.md)。

- 设计文档：`docs/design.md`
- 环境变量模板：`.env.example`

## 核心模型

一个项目对应一个主容器。同一个模型支持 Git 项目、已有目录项目和纯镜像项目：

- `workspacePath`：宿主机项目工作区，必须位于 `OPS_PROJECTS_ROOTS` 下；纯镜像项目可以为空。
- `codePath`：相对工作区的代码目录，默认 `.`；Git 项目检出到这里。
- `volumes`：真正的 Docker 挂载，来源可以是工作区、代码目录、允许的宿主机绝对路径或命名卷。
- `prepareDirs`：创建目录并设置权限，支持递归区分目录/文件权限；和挂载独立。
- `managedFiles`：外部粘贴完整内容的文件，例如 `config.json`、`htpasswd`；支持工作区、代码目录和宿主绝对路径。

平台不按 Yii2 或任何框架自动推断 runtime、日志、supervisor 路径。需要什么目录、文件和挂载，全部由项目配置显式决定。

## 功能

- 项目列表、实时状态、搜索、分页、状态统计和批量启动/停止/重启
- 通用单容器规格：镜像 `pull/build/local`、端口、环境变量、敏感变量标记、挂载、准备目录、托管文件、重启策略
- 项目详情 API 对敏感变量统一打码；管理员编辑通过独立接口回显真实值，普通用户无权读取
- Git 同步、镜像准备、规格漂移确认、容器级失败回退
- 纯镜像项目：无需工作区，可用宿主托管文件 + 宿主挂载提供配置和 `htpasswd`
- 项目复制：带入完整配置和托管文件内容，自动建议不冲突的名称、容器名、工作区和宿主机端口
- 扫描现有容器并纳管：`managed` 可重建，`observed` 只做查看、启停、日志和终端
- 容器日志、WebSocket 终端、主机 CPU/内存/磁盘/负载
- 服务端 session + CSRF、登录限流、单管理员和多普通用户、审计记录
- 任务 SSE 实时日志、中文日志字节偏移重放、任务/审计/session 清理
- 所有确认、告警和输入弹窗统一使用 Element Plus 与项目内统一弹窗组件

## 配置

所有环境和主机差异都从 `.env` 或项目记录读取，不在代码中写死项目根目录、Docker/Git/MySQL 地址、镜像地址、端口或容器名。`.env.example` 按八组编写，每组有用途说明，每个配置有格式和示例。

关键配置：

- `OPS_PROJECTS_ROOTS`：逗号分隔的绝对项目根目录，例如 `/var/www,/srv/apps`
- `OPS_ALLOWED_HOST_PATHS`：额外允许挂载或作为宿主资源基准的绝对路径，例如 `/etc/hosts,/srv/app-config`
- `OPS_ADDR`：平台监听地址
- `OPS_DB_DSN`：MySQL DSN，必须开启 `parseTime=true`
- `OPS_OPERATOR_CAN_DEPLOY`、`OPS_OPERATOR_CAN_TERMINAL`：普通用户权限开关，默认都为 `true`（变量名中的 operator 是内部角色名）
- `OPS_DOCKER_USE_SUDO`：Docker 需要 `sudo -n` 时设为 `true`

## 本地启动

前置条件：Go 1.26.11+、MySQL 8.0+、Docker CLI。`.env` 中的路径使用绝对路径。`OPS_PROJECTS_ROOTS` 可以指向任意允许的目录，代码不要求项目位于 `/var/www`。

```bash
cp .env.example .env
chmod 600 .env
# 编辑 .env：数据库、session secret、初始管理员、项目根目录、Docker/Git 路径
make build
./build/docker-ops --env .env migrate
./build/docker-ops --env .env doctor
./build/docker-ops --env .env web
```

访问 `http://127.0.0.1:8090`。如果 `users` 表为空，启动会使用 `OPS_INITIAL_ADMIN_USERNAME` / `OPS_INITIAL_ADMIN_PASSWORD` 创建 admin，首次登录强制改密。初始密码不能使用模板中的 `change-me` 占位值。

## 常用命令

```bash
make test
make vet
make doctor
make migrate
make run
```

`docker-ops migrate` 也需要获取同一个 `OPS_INSTANCE_LOCK`；服务运行期间不能执行迁移。生产建议 `OPS_DB_AUTO_MIGRATE=false`，升级时显式迁移。

## 部署

`deploy/docker-ops.service` 是参考 unit。`ProtectSystem=full` 默认只读 `/usr`、`/boot`、`/efi`、`/etc`，`/var`、`/srv`、`/home`、`/opt` 仍可写；项目根目录在其他只读路径时，按实际值追加 `ReadWritePaths`。

平台需要访问 Docker daemon，属于高权限服务。生产部署请使用专用系统账号、限制 Web 监听地址、为 `.env` 设置 `0600` 权限，并保护 `var/` 下的日志和数据库备份。

## 测试

```bash
gofmt -w $(find . -name '*.go' -not -path './vendor/*')
node --check web/static/app.js
go build ./...
go vet ./...
go test ./... -count=1
make build
./build/docker-ops --env .env doctor
```

逻辑测试覆盖路径穿越与 symlink、托管文件完整内容继承/校验/脱敏、Git URL、Docker/Git argv、端口冲突、权限、复制建议、会话和 migration 一致性。

真实验收需要本机 Docker daemon、一个独立的 MySQL 数据库和一个允许的绝对项目目录。浏览器需要实际检查登录、项目列表、详情、新建、编辑、复制、托管文件回显、扫描纳管、任务日志、配置说明弹窗和窄屏布局。

## 安全

安全问题请按 [SECURITY.md](SECURITY.md) 私密报告，不要公开提交真实密码、DSN、session secret、cookie 或生产数据。

## 贡献

开发环境、提交前检查和 PR 要求见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 许可证

本项目使用 MIT 许可证，详见 [LICENSE](LICENSE)。随仓库分发的前端第三方组件声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
