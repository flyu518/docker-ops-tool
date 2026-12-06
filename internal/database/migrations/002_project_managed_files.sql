CREATE TABLE IF NOT EXISTS `project_managed_files` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `project_id` BIGINT UNSIGNED NOT NULL,
  `path` VARCHAR(512) NOT NULL COMMENT '相对资源基准的文件路径，host 基准时为绝对路径',
  `content` MEDIUMTEXT NOT NULL COMMENT '完整文件内容，保存后 API 不回显',
  `mode` VARCHAR(8) NOT NULL DEFAULT '0644' COMMENT '写入后的文件权限',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_project_managed_files_path` (`project_id`, `path`),
  CONSTRAINT `fk_project_managed_files_project` FOREIGN KEY (`project_id`) REFERENCES `projects` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='项目外部文件内容';
