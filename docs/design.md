# Docker Ops Tool 设计文档

> - 状态：已实现
> - 更新日期：2026-12-06
> - 代码目录：仓库根目录
> - 说明：本文档仅描述通用实现，不包含真实凭据、生产数据或内部地址。

## 1. 目标与边界

这是一个单机测试环境的 Docker 项目运维台，用来替代“登录服务器、找目录、手动执行启动脚本、手动更新容器”的重复操作。

平台管理本机 Docker，不管理多台服务器，不实现 Kubernetes，不实现 CI/CD。一个项目对应一个主容器；多容器 compose 项目可以以 `observed`（仅接管）方式接入，查看状态、日志和执行启停，不由平台重建。

平台不按 Yii2、PHP、Python 或任何框架推断目录结构。是否需要 `runtime`、`api/runtime`、`console/runtime`、日志目录、nginx 配置或 supervisor 配置，全部由项目配置者显式填写。`runtime` 字段只作为项目类型标记，不参与部署参数生成。

## 2. 项目模型

### 2.1 三种使用方式

同一个项目模型可以表达三类项目：

| 方式 | 工作区 | Git | 代码挂载 | 典型场景 |
|---|---|---|---|---|
| Git 项目 | 必填 | 开启 | 可选，通常 `code:.` → `/application` | 平台负责拉代码后重建容器 |
| 已有目录项目 | 必填 | 关闭 | 可选，直接使用服务器已有目录 | 代码已经由其他流程维护 |
| 纯镜像项目 | 可空 | 关闭 | 通常不挂代码 | 代码在镜像内，只挂配置、日志或命名卷 |

### 2.2 工作区与代码目录

- `workspacePath` 是宿主机上的项目工作区绝对路径，必须位于 `OPS_PROJECTS_ROOTS` 的某个根目录下。纯镜像项目可以为空。
- `codePath` 是相对工作区的代码目录，默认 `.`。可以是 `src`、`app` 等子目录，但不能是绝对路径，不能越界，不能进入 `.git`。
- 开启 Git 时，代码检出或更新到 `workspacePath/codePath`。
- 关闭 Git 时，平台不执行 clone、fetch 或 reset，只使用已经存在的目录。
- 同一工作区不能同时被两个 `managed` 项目使用，避免两个项目互相覆盖文件和权限。

### 2.3 镜像

`imageMode` 支持三种来源：

- `pull`：从镜像仓库拉取 `imageRepo:imageTag`。
- `build`：在代码目录内使用 `buildContext` 和 `dockerfile` 构建镜像。
- `local`：直接使用本机已有镜像，可以填 `repo:tag` 或镜像 ID。

镜像名、tag、构建上下文和 Dockerfile 都由项目配置决定，代码中没有默认镜像或固定仓库地址。

### 2.4 端口、环境变量和敏感标记

- `ports` 保存宿主机端口、容器端口、协议和可选绑定 IP。
- `envVars` 是键值对；变量名必须以字母或下划线开头。
- `secretEnvKeys` 是环境变量名数组。被标记的变量在项目详情 API、预览、任务输入和审计中显示为固定掩码，但容器内仍然使用真实值。
- 管理员编辑项目时，编辑弹窗通过独立的 `edit` 接口读取真实环境变量；复制项目时通过 `copy-preview` 读取。两者都只对管理员开放。
- 敏感标记只影响展示，不改变 Docker 参数。

### 2.5 挂载

`volumes` 是纯粹的 Docker `--mount` 参数，不负责创建目录或文件。

| `sourceType` | `source` 含义 |
|---|---|
| `workspace` | 相对 `workspacePath` 的路径 |
| `code` | 相对 `codePath` 的路径 |
| `host` | `OPS_ALLOWED_HOST_PATHS` 内的宿主机绝对路径 |
| `volume` | Docker 命名卷名称 |

目录和普通文件都可以作为 bind mount 来源。挂载支持 `readOnly`。创建容器前会复核来源存在且类型匹配；缺失时返回明确错误，不会静默创建。

### 2.6 准备目录

`prepareDirs` 与挂载独立，只负责创建目录和修改权限。

```json
{
  "base": "code",
  "path": "runtime",
  "mode": "0775",
  "recursive": true,
  "dirMode": "0775",
  "fileMode": "0644"
}
```

- `base` 可以是 `workspace`、`code` 或 `host`。
- `mode` 是目录本身权限，支持 `0000` 到 `7777` 的八进制权限。
- 已经存在的目录和文件也会重新应用权限，不会因为存在而跳过。
- `recursive=true` 时，子目录使用 `dirMode`，普通文件使用 `fileMode`。
- 递归会跳过 `.git` 和符号链接，不跟随链接修改工作区外的文件。

Yii2 基础版通常只有一个 `runtime` 目录，高级版有 `api/runtime` 和 `console/runtime`。平台不识别模板类型，也不自动推断这些目录；需要时分别添加多条准备目录配置即可，例如 `code:runtime`、`code:api/runtime`、`code:console/runtime`。

### 2.7 托管文件

`managedFiles` 用于保存需要由平台写入的完整文件内容，例如 `docker/config/config.json` 和 `htpasswd`。

```json
{
  "base": "code",
  "path": "docker/config/config.json",
  "content": "{...完整内容...}",
  "mode": "0640"
}
```

- `base` 可以是 `workspace`、`code` 或 `host`。
- `host` 基准必须使用允许列表内的绝对路径。
- 单个文件最多 256 KiB，每个项目最多 32 个。
- 新文件必须提供完整内容；编辑已保存文件时留空表示保持原内容。
- 项目列表、详情、任务输入和日志只返回路径、权限、大小、更新时间，不返回文件内容。
- 管理员编辑项目时，通过 `edit` 接口读取真实环境变量，通过 `managed-files` 接口读取完整文件内容；复制项目时通过 `copy-preview` 一次读取两者。
- 写入使用同目录临时文件加原子 rename；父目录不存在时按 `0775` 创建。

## 3. 纯镜像项目与 htpasswd

纯镜像项目可以没有工作区、没有 Git、没有代码挂载，只需要镜像、端口、环境变量和可选挂载。

需要完整配置文件和 `htpasswd` 时：

1. 在“文件与目录 → 托管文件”中添加 `base=host` 文件，例如 `/srv/app-config/my-app/config.json` 和 `/srv/app-config/my-app/htpasswd`，粘贴完整内容。
2. 在“挂载”中添加 `sourceType=host`，可以挂载整个配置目录，也可以分别挂载单个文件。
3. 确保 `OPS_ALLOWED_HOST_PATHS` 包含配置目录或文件。
4. 更新部署时，平台先检查旧容器归属和规格漂移（未确认会直接拒绝），再准备目录、写入托管文件、复核挂载来源，最后创建容器。

## 4. 更新部署

部署由后台任务执行，页面关闭后任务继续运行。流程如下：

1. 读取项目快照，校验版本、模式、权限和忙碌状态，获取项目锁与路径锁；部署期间不能编辑同一项目。
2. 校验配置、路径、端口、磁盘和镜像，并检查旧容器归属、未声明的命名卷和规格漂移；存在未确认的严重规格漂移时直接拒绝，不创建任务、不写文件。
3. 读取托管文件完整内容，生成不可变部署快照，创建排队任务。
4. 后台任务开始执行时、任何 Git 同步、目录准备和文件写入之前，再次检查旧容器归属、命名卷和规格漂移；不通过立即失败，不产生宿主副作用。
5. 开启 Git 时执行 clone 或 fetch + `reset --hard` 到目标分支。
6. 创建或修正全部准备目录，并应用权限。
7. 写入全部托管文件；文件权限以托管文件配置为准。
8. 复核所有挂载来源存在。
9. 准备镜像：拉取、构建或检查本地镜像。
10. 停止旧容器并改名为带任务 ID 的备份容器。
11. 创建并启动新容器，检查 running、重启次数、健康检查和稳定时间。
12. 成功时删除备份；失败时删除新容器并恢复旧容器。

回退只针对容器。Git 代码、托管文件、准备目录和镜像不会自动回滚；任务日志会明确记录失败原因和回退结果。

## 5. 复制与纳管

### 5.1 复制配置

管理员可以在项目列表或详情页点击“复制配置”。复制会带入镜像、端口、环境变量、工作区、代码目录、挂载、准备目录、托管文件完整内容和重启策略，并自动生成不冲突的项目名、容器名、工作区和宿主机端口。

- Git 项目的新工作区会在首次部署时创建。
- 非 Git 项目的新工作区不会自动创建；复制弹窗会提示先创建目录，或改成已有的独立目录。
- 宿主端口会自动避开平台监听端口和其他项目端口。
- 保存前仍可修改全部字段。

### 5.2 扫描纳管

“扫描 Docker 容器”会读取本机容器、端口、挂载、环境变量和镜像信息。

- `observed`：只查看、启停、重启、日志和终端，不重建、不部署、不删除容器。compose 容器建议使用此模式。
- `managed`：平台按当前镜像、端口、环境变量、挂载和重启策略保存规格，后续可以重建。自定义 network、privileged、capabilities、devices 或资源限制目前不会写回容器，扫描结果会给出警告。

## 6. 数据与 API

数据库使用 MySQL，主要表：

| 表 | 用途 |
|---|---|
| `users` | 账号、角色、强制改密、会话版本 |
| `sessions` | 服务端会话和 CSRF |
| `projects` | 单容器项目规格 |
| `project_managed_files` | 托管文件完整内容 |
| `jobs` | 异步任务、日志、脱敏输入快照和结果 |
| `audit_logs` | 操作审计 |
| `schema_migrations` | schema 版本 |

`dbs/schema.sql` 是全量结构快照，`internal/database/migrations/*.sql` 是增量迁移。新库可以直接执行 `docker-ops migrate`，不需要手工导入快照。

主要接口：

- `POST /api/auth/login`、`POST /api/auth/logout`、`POST /api/auth/change-password`
- `GET /api/projects`、`GET /api/projects/:id`
- `GET /api/projects/:id/edit`（管理员，编辑表单读取真实环境变量）
- `POST /api/projects`、`PUT /api/projects/:id`、`DELETE /api/projects/:id`
- `GET /api/projects/:id/copy-preview`
- `GET /api/projects/:id/managed-files`
- `POST /api/projects/:id/start|stop|restart|deploy`
- `POST /api/projects/batch`
- `GET /api/projects/:id/logs`、`GET /api/projects/:id/terminal`
- `GET /api/containers/discover`、`POST /api/containers/:name/adopt`
- `GET /api/jobs`、`GET /api/jobs/:id`、`GET /api/jobs/:id/stream`
- `GET /api/system`、`GET /api/system/disk`
- 管理员：`/api/users`、`/api/audit`

## 7. 前端约定

- Vue 3 global build、Element Plus、xterm.js 全部作为本地静态资源嵌入二进制，不使用 CDN，也不要求 Node 构建链。
- 表格、下拉框、输入框、复选框、抽屉、弹窗统一使用 Element Plus。
- 确认、告警、输入和危险操作统一走 `modal-shell` 与 `openDialog`，不使用浏览器原生 `alert`、`confirm` 或 `prompt`。
- 项目表单按“基本信息 → 代码来源 → 运行镜像 → 端口 → 环境变量 → 挂载 → 文件与目录 → 备注预览”组织。
- 项目列表一次 `docker ps -a` 获取状态快照，避免逐个项目串行 inspect。
- 静态入口使用 `no-store`；`app.js` 和 `style.css` 使用 ETag 重新校验；带版本参数的 vendor 资源才使用长期缓存。

## 8. 安全与权限

- 服务端 session + CSRF；修改密码、重置密码和禁用用户会使旧会话失效。
- 登录接口有失败次数限制；HTTP 只建议在 VPN 或内网使用，HTTPS 时设置 `OPS_COOKIE_SECURE=true`。
- 角色为单管理员加多普通用户（内部角色名 `operator`）。普通用户默认允许部署和终端，可通过 `OPS_OPERATOR_CAN_DEPLOY`、`OPS_OPERATOR_CAN_TERMINAL` 关闭。
- 所有宿主机路径都经过 Clean、EvalSymlinks、允许根校验，并拒绝 `..`、符号链接、`.git`、控制字符和非法挂载目标。
- 容器名、镜像名、命名卷名和端口都做白名单校验，Docker/Git 命令使用参数数组，不经过 shell。
- 敏感环境变量在项目详情 API、预览、任务输入和审计中脱敏；只有管理员专用的 `edit` 与 `copy-preview` 接口返回原始值。
- 单实例 flock 防止多个平台进程同时操作容器；MySQL advisory lock 防止迁移并发。

## 9. 环境配置

所有环境差异从 `.env` 或进程环境变量读取，代码不写死项目根目录、Docker/Git/MySQL 地址、镜像地址、端口或容器名。

`.env.example` 分为八组，每组有用途说明，每个配置有格式和示例：

1. 服务监听、项目目录与主机资源
2. MySQL
3. 登录会话
4. 初始管理员
5. Docker 与 Git
6. 部署稳定检查与退出
7. 普通用户权限与容器终端
8. 任务日志、队列与数据保留

关键配置：

- `OPS_PROJECTS_ROOTS`：项目根目录，逗号分隔，例如 `/var/www,/srv/apps`
- `OPS_ALLOWED_HOST_PATHS`：额外允许挂载或写入的宿主路径，例如 `/etc/hosts,/srv/app-config`
- `OPS_ADDR`：平台监听地址
- `OPS_DB_DSN`：MySQL DSN，必须带 `parseTime=true`
- `OPS_DOCKER_BIN`、`OPS_GIT_BIN`：命令绝对路径
- `OPS_DOCKER_USE_SUDO`：Docker 需要 `sudo -n` 时设为 `true`
- `OPS_DB_AUTO_MIGRATE`：生产建议 `false`，升级时显式执行 `docker-ops migrate`

## 10. 启动与部署

```bash
cp .env.example .env
chmod 600 .env
# 修改数据库、session secret、初始管理员、项目根目录和 Docker/Git 路径
make build
./build/docker-ops --env .env migrate
./build/docker-ops --env .env doctor
./build/docker-ops --env .env web
```

平台自身不容器化，参考 `deploy/docker-ops.service` 使用 systemd 运行。项目根目录如果位于 systemd 的只读路径，需要按实际路径追加 `ReadWritePaths`。

## 11. 验证

```bash
gofmt -w $(find . -name '*.go' -not -path './vendor/*')
node --check web/static/app.js
go build ./...
go vet ./...
go test ./... -count=1
make build
./build/docker-ops --env .env doctor
```

逻辑测试覆盖路径穿越、符号链接、允许根、托管文件继承与脱敏、Git URL、Docker/Git argv、端口冲突、权限、复制建议、会话和 migration 一致性。真实验收还需要本机 Docker、MySQL 和一个允许的项目目录，并在浏览器中实际完成登录、项目列表、详情、新建、编辑、复制、托管文件回显、扫描纳管、任务日志和窄屏布局检查。

## 12. 已知限制

- 一个项目只对应一个主容器；compose 项目使用 `observed`。
- 不支持覆盖容器 command/entrypoint。
- 批量操作只支持启动、停止、重启，不支持批量更新部署。
- 部署失败只回退容器，不回滚代码、文件、目录权限或镜像。
- 平台不会自动识别或复制仓库中的脱敏配置模板；完整配置必须通过托管文件或项目仓库提供。
