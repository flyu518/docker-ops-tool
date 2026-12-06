-- Docker Ops Tool 初始数据库快照。由部署方先创建数据库：
-- CREATE DATABASE docker_ops CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `users` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `username` VARCHAR(64) NOT NULL,
  `password_hash` VARCHAR(255) NOT NULL,
  `role` VARCHAR(32) NOT NULL DEFAULT 'operator' COMMENT 'admin/operator',
  `must_change_password` TINYINT(1) NOT NULL DEFAULT 1,
  `disabled` TINYINT(1) NOT NULL DEFAULT 0,
  `session_version` INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '改密/重置/禁用后递增，使旧会话失效',
  `last_login_at` DATETIME(3) NULL,
  `last_login_ip` VARCHAR(64) NOT NULL DEFAULT '',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_users_username` (`username`),
  KEY `idx_users_role` (`role`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='平台用户';

CREATE TABLE IF NOT EXISTS `projects` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `name` VARCHAR(100) NOT NULL COMMENT '显示名称',
  `container_name` VARCHAR(128) NOT NULL COMMENT 'Docker 容器名',
  `env` VARCHAR(32) NOT NULL DEFAULT 'dev' COMMENT '环境标识，如 dev/test',
  `mode` VARCHAR(16) NOT NULL DEFAULT 'managed' COMMENT 'managed=可重建/部署；observed=仅接管现有容器',
  `runtime` VARCHAR(32) NOT NULL DEFAULT 'custom' COMMENT 'yii2/php/python/custom，仅用于项目类型标记',
  `image_mode` VARCHAR(16) NOT NULL DEFAULT 'pull' COMMENT 'pull/build/local',
  `image_repo` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '镜像仓库，不含 tag；build 时作为目标镜像名',
  `image_tag` VARCHAR(128) NOT NULL DEFAULT '' COMMENT '镜像版本',
  `build_context` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '相对代码目录的构建上下文，image_mode=build 时使用',
  `dockerfile` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '相对构建上下文的 Dockerfile，空则用 Dockerfile',
  `git_enabled` TINYINT(1) NOT NULL DEFAULT 1,
  `git_url` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '完整 Git 地址，可为空',
  `git_remote` VARCHAR(64) NOT NULL DEFAULT 'origin' COMMENT 'Git remote 名称',
  `git_branch` VARCHAR(128) NOT NULL DEFAULT 'dev',
  `git_submodules` TINYINT(1) NOT NULL DEFAULT 0 COMMENT '部署后是否执行 git submodule update --init --recursive',
  `workspace_path` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '项目工作区绝对路径，必须在 OPS_PROJECTS_ROOTS 下；纯镜像项目可为空',
  `code_path` VARCHAR(512) NOT NULL DEFAULT '.' COMMENT '代码目录相对工作区的路径，Git 检出到此目录；默认 .',
  `working_dir` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '容器工作目录，空则用镜像默认值',
  `ports` JSON NOT NULL COMMENT '[{"host":8079,"container":80,"protocol":"tcp","hostIp":""}]',
  `env_vars` JSON NOT NULL COMMENT '{"KEY":"VALUE"}',
  `secret_env_keys` JSON NOT NULL COMMENT '["DB_PASSWORD"]，只影响 API/日志/预览脱敏，不影响 docker create',
  `volumes` JSON NOT NULL COMMENT '[{"source":".","sourceType":"code","target":"/application","readOnly":false}]',
  `prepare_dirs` JSON NOT NULL COMMENT '[{"base":"code","path":"runtime","mode":"0775","recursive":false}]',
  `restart_policy` VARCHAR(32) NOT NULL DEFAULT 'always',
  `notes` VARCHAR(1000) NOT NULL DEFAULT '',
  `version` INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '乐观锁版本号',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_projects_container_name` (`container_name`),
  KEY `idx_projects_name` (`name`),
  KEY `idx_projects_env` (`env`),
  KEY `idx_projects_mode` (`mode`),
  KEY `idx_projects_runtime` (`runtime`),
  KEY `idx_projects_workspace_path` (`workspace_path`(255))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='项目配置';

CREATE TABLE IF NOT EXISTS `project_managed_files` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `project_id` BIGINT UNSIGNED NOT NULL,
  `base` VARCHAR(16) NOT NULL DEFAULT 'workspace' COMMENT 'workspace/code/host',
  `path` VARCHAR(512) NOT NULL COMMENT '相对 base 的路径；base=host 时为绝对路径',
  `content` MEDIUMTEXT NOT NULL COMMENT '完整文件内容，保存后 API 不回显',
  `mode` VARCHAR(8) NOT NULL DEFAULT '0644' COMMENT '写入后的文件权限',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_project_managed_files_project` (`project_id`),
  UNIQUE KEY `uk_project_managed_files_path` (`project_id`, `base`, `path`),
  CONSTRAINT `fk_project_managed_files_project` FOREIGN KEY (`project_id`) REFERENCES `projects` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='项目外部文件内容';

CREATE TABLE IF NOT EXISTS `sessions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `token_hash` CHAR(64) NOT NULL COMMENT 'session token 的 SHA-256 hex',
  `csrf_token_hash` CHAR(64) NOT NULL COMMENT 'CSRF token 的 SHA-256 hex',
  `user_id` BIGINT UNSIGNED NOT NULL,
  `session_version` INT UNSIGNED NOT NULL,
  `ip` VARCHAR(64) NOT NULL DEFAULT '',
  `user_agent` VARCHAR(512) NOT NULL DEFAULT '',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `last_seen_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `expires_at` DATETIME(3) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_sessions_token_hash` (`token_hash`),
  KEY `idx_sessions_user_id` (`user_id`),
  KEY `idx_sessions_expires_at` (`expires_at`),
  CONSTRAINT `fk_sessions_user` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='登录会话';

CREATE TABLE IF NOT EXISTS `jobs` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `project_id` BIGINT UNSIGNED NULL,
  `project_name` VARCHAR(100) NOT NULL DEFAULT '',
  `project_version` INT UNSIGNED NULL COMMENT '入队时的项目版本快照',
  `operator_user_id` BIGINT UNSIGNED NULL,
  `operator_username` VARCHAR(64) NOT NULL DEFAULT '',
  `type` VARCHAR(32) NOT NULL COMMENT 'start/stop/restart/deploy/batch_start/batch_stop/batch_restart',
  `status` VARCHAR(32) NOT NULL COMMENT 'queued/running/success/failed/interrupted',
  `summary` VARCHAR(1000) NOT NULL DEFAULT '',
  `input` JSON NULL COMMENT '部署参数和脱敏项目规格快照',
  `log` MEDIUMTEXT NULL,
  `log_truncated` TINYINT(1) NOT NULL DEFAULT 0,
  `result` JSON NULL COMMENT '批量操作逐项结果',
  `operator_ip` VARCHAR(64) NOT NULL DEFAULT '',
  `queued_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `started_at` DATETIME(3) NULL,
  `finished_at` DATETIME(3) NULL,
  `duration_ms` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (`id`),
  KEY `idx_jobs_project_id` (`project_id`),
  KEY `idx_jobs_operator_user_id` (`operator_user_id`),
  KEY `idx_jobs_type` (`type`),
  KEY `idx_jobs_status` (`status`),
  KEY `idx_jobs_queued_at` (`queued_at`),
  KEY `idx_jobs_started_at` (`started_at`),
  CONSTRAINT `fk_jobs_project` FOREIGN KEY (`project_id`) REFERENCES `projects` (`id`) ON DELETE SET NULL,
  CONSTRAINT `fk_jobs_operator` FOREIGN KEY (`operator_user_id`) REFERENCES `users` (`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='操作任务';

CREATE TABLE IF NOT EXISTS `audit_logs` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `project_id` BIGINT UNSIGNED NULL,
  `project_name` VARCHAR(100) NOT NULL DEFAULT '',
  `operator_user_id` BIGINT UNSIGNED NULL,
  `operator_username` VARCHAR(64) NOT NULL DEFAULT '',
  `job_id` BIGINT UNSIGNED NULL,
  `action` VARCHAR(64) NOT NULL COMMENT 'project.create/project.update/project.start/project.deploy/auth.login 等',
  `result` VARCHAR(16) NOT NULL COMMENT 'success/failed/denied',
  `detail` VARCHAR(2000) NOT NULL DEFAULT '',
  `operator_ip` VARCHAR(64) NOT NULL DEFAULT '',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_audit_project_id` (`project_id`),
  KEY `idx_audit_operator_user_id` (`operator_user_id`),
  KEY `idx_audit_job_id` (`job_id`),
  KEY `idx_audit_action` (`action`),
  KEY `idx_audit_created_at` (`created_at`),
  CONSTRAINT `fk_audit_project` FOREIGN KEY (`project_id`) REFERENCES `projects` (`id`) ON DELETE SET NULL,
  CONSTRAINT `fk_audit_operator` FOREIGN KEY (`operator_user_id`) REFERENCES `users` (`id`) ON DELETE SET NULL,
  CONSTRAINT `fk_audit_job` FOREIGN KEY (`job_id`) REFERENCES `jobs` (`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='操作审计';

CREATE TABLE IF NOT EXISTS `schema_migrations` (
  `version` BIGINT UNSIGNED NOT NULL,
  `name` VARCHAR(255) NOT NULL,
  `applied_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='数据库版本';

INSERT INTO `schema_migrations` (`version`, `name`) VALUES (4, '004_resource_model')
ON DUPLICATE KEY UPDATE `version` = `version`;
