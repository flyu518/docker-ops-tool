ALTER TABLE `projects` CHANGE COLUMN `host_path` `workspace_path` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '项目工作区绝对路径，必须在 OPS_PROJECTS_ROOTS 下；纯镜像项目可为空';
ALTER TABLE `projects` ADD COLUMN `code_path` VARCHAR(512) NOT NULL DEFAULT '.' AFTER `workspace_path`;
ALTER TABLE `projects` DROP INDEX `idx_projects_host_path`;
ALTER TABLE `projects` ADD KEY `idx_projects_workspace_path` (`workspace_path`(255));
ALTER TABLE `projects` DROP COLUMN `config_templates`;

ALTER TABLE `project_managed_files` ADD COLUMN `base` VARCHAR(16) NOT NULL DEFAULT 'workspace' AFTER `project_id`;
ALTER TABLE `project_managed_files` ADD KEY `idx_project_managed_files_project` (`project_id`);
ALTER TABLE `project_managed_files` DROP INDEX `uk_project_managed_files_path`;
ALTER TABLE `project_managed_files` ADD UNIQUE KEY `uk_project_managed_files_path` (`project_id`, `base`, `path`);
