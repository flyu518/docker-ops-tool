package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"docker-ops-tool/internal/api"
	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/git"
	"docker-ops-tool/internal/jobs"
	"docker-ops-tool/internal/metrics"
	"docker-ops-tool/internal/projects"
	"docker-ops-tool/internal/terminal"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var envFile string

func main() {
	root := newRootCommand()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "docker-ops",
		Short:         "单机 Docker 项目运维台",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&envFile, "env", "", "dotenv 文件路径（默认 .env）")
	root.AddCommand(newWebCommand(), newMigrateCommand(), newDoctorCommand(), newAdminCommand(), newVersionCommand())
	return root
}

func newWebCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "web",
		Short: "启动 Web 服务",
		RunE:  runWeb,
	}
}

func newMigrateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "执行数据库 migration",
		RunE:  runMigrate,
	}
}

func newDoctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "检查配置、数据库、Docker、Git 和路径",
		RunE:  runDoctor,
	}
}

func newAdminCommand() *cobra.Command {
	command := &cobra.Command{Use: "admin", Short: "管理员维护命令"}
	command.AddCommand(&cobra.Command{
		Use:   "reset-password [username]",
		Short: "交互式重置管理员密码",
		Args:  cobra.MaximumNArgs(1),
		RunE:  runResetPassword,
	})
	return command
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "打印版本",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("docker-ops development")
		},
	}
}

func loadConfig() (*config.Config, error) {
	path := config.EnvFile([]string{"--env", envFile})
	return config.Load(path)
}

func runWeb(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := newLogger()
	ctx := context.Background()

	lock, err := acquireInstanceLock(cfg.InstanceLock)
	if err != nil {
		return err
	}
	defer lock.Close()

	db, err := database.Open(ctx, cfg.DBDSN, cfg.DBMaxOpen, cfg.DBMaxIdle)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := prepareSchema(ctx, db, cfg.DBAutoMigrate); err != nil {
		return err
	}
	store := database.NewStore(db)
	if _, err := store.MarkActiveJobsInterrupted(ctx); err != nil {
		return fmt.Errorf("mark interrupted jobs: %w", err)
	}
	authService, err := auth.NewService(store, cfg)
	if err != nil {
		return fmt.Errorf("create auth service: %w", err)
	}
	if err := authService.EnsureInitialAdmin(ctx); err != nil {
		return fmt.Errorf("initialize admin: %w", err)
	}

	pathGuard, err := projects.NewPathGuard(cfg)
	if err != nil {
		return fmt.Errorf("initialize project paths: %w", err)
	}
	dockerClient := docker.NewClient(cfg)
	gitClient := git.NewClient(cfg)
	projectService := projects.NewService(cfg, store, dockerClient, gitClient, pathGuard)
	jobManager := jobs.NewManager(store, cfg)
	jobManager.Start()
	collector := metrics.NewCollector(cfg)
	go func() {
		warmCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := collector.HostSnapshot(warmCtx); err != nil {
			slog.Warn("warm host metrics failed", "error", err)
		}
	}()
	terminalService := terminal.NewService(cfg, projectService, dockerClient)
	ready := func(checkCtx context.Context) error {
		if err := store.Ping(checkCtx); err != nil {
			return fmt.Errorf("mysql: %w", err)
		}
		if _, err := database.CheckVersion(checkCtx, db); err != nil {
			return err
		}
		if _, err := dockerClient.Version(checkCtx); err != nil {
			return fmt.Errorf("docker: %w", err)
		}
		return nil
	}
	server, err := api.NewServer(cfg, store, authService, projectService, jobManager, collector, terminalService, dockerClient, ready)
	if err != nil {
		jobManager.Shutdown(context.Background())
		return err
	}
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	cleanupDone := make(chan struct{})
	var cleanupOnce sync.Once
	go runCleanupLoop(ctx, store, jobManager, cleanupDone, cfg)

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		cleanupOnce.Do(func() { close(cleanupDone) })
		jobManager.Shutdown(context.Background())
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}
	logger.Info("docker-ops started", "addr", cfg.Addr, "roots", cfg.ProjectsRoots, "docker", cfg.DockerBin)
	serveErr := make(chan error, 1)
	go func() {
		err := httpServer.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	signalCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case <-signalCtx.Done():
		logger.Info("shutdown signal received")
	case err := <-serveErr:
		cleanupOnce.Do(func() { close(cleanupDone) })
		jobManager.Shutdown(context.Background())
		return fmt.Errorf("http server: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("http shutdown failed", "error", err)
	}
	jobManager.Shutdown(shutdownCtx)
	cleanupOnce.Do(func() { close(cleanupDone) })
	return nil
}

func runMigrate(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	lock, err := acquireInstanceLock(cfg.InstanceLock)
	if err != nil {
		return err
	}
	defer lock.Close()
	db, err := database.Open(context.Background(), cfg.DBDSN, cfg.DBMaxOpen, cfg.DBMaxIdle)
	if err != nil {
		return err
	}
	defer db.Close()
	applied, err := database.Migrate(context.Background(), db)
	if err != nil {
		return err
	}
	required, err := database.RequiredVersion()
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	if len(applied) == 0 {
		fmt.Printf("database is up to date (version %d)\n", required)
		return nil
	}
	fmt.Printf("applied migrations: %v (current version %d)\n", applied, required)
	return nil
}

func runDoctor(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var problems []string
	var warnings []string
	check := func(label string, fn func() error) {
		if err := fn(); err != nil {
			problems = append(problems, label+": "+err.Error())
			fmt.Printf("[FAIL] %s: %v\n", label, err)
			return
		}
		fmt.Printf("[ OK ] %s\n", label)
	}
	warn := func(label string, err error) {
		warnings = append(warnings, label+": "+err.Error())
		fmt.Printf("[WARN] %s: %v\n", label, err)
	}
	check("config", func() error { return cfg.Validate() })
	var pathGuard *projects.PathGuard
	check("paths roots", func() error {
		guard, err := projects.NewPathGuard(cfg)
		if err == nil {
			pathGuard = guard
		}
		return err
	})
	if pathGuard != nil {
		for _, root := range pathGuard.Roots() {
			root := root
			check("project root "+root, func() error { return checkWritableExistingDir(root) })
		}
		for _, allowed := range pathGuard.Allowed() {
			allowed := allowed
			check("allowed host path "+allowed, func() error {
				info, err := os.Stat(allowed)
				if err != nil {
					return err
				}
				if info.IsDir() {
					_, err := os.ReadDir(allowed)
					return err
				}
				return checkOptionalReadable(allowed)
			})
		}
	}
	check("instance lock directory", func() error { return checkWritableDir(filepath.Dir(cfg.InstanceLock)) })
	check("log directory", func() error { return checkWritableDir(cfg.LogDir) })
	check("git binary", func() error { _, err := exec.LookPath(cfg.GitBin); return err })
	check("git ssh key", func() error { return checkOptionalReadable(cfg.GitSSHKey) })
	check("git known_hosts", func() error { return checkOptionalReadable(cfg.GitSSHKnownHosts) })
	check("docker binary", func() error { _, err := exec.LookPath(cfg.DockerBin); return err })

	gitClient := git.NewClient(cfg)
	dockerClient := docker.NewClient(cfg)
	check("docker daemon", func() error { _, err := dockerClient.Version(ctx); return err })
	check("docker info", func() error {
		cmd := dockerClient.Command(ctx, "info", "--format", "{{.ServerVersion}}")
		output, err := cmd.Output()
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(output)) == "" {
			return errors.New("empty docker version")
		}
		return nil
	})
	if output, err := dockerClient.Command(ctx, "info", "--format", "{{.LoggingDriver}}").Output(); err == nil {
		if strings.TrimSpace(string(output)) == "json-file" && !dockerLogRotationConfigured() {
			warn("docker log rotation", errors.New("json-file driver has no max-size/max-file in daemon.json"))
		}
	}

	db, dbErr := database.Open(ctx, cfg.DBDSN, cfg.DBMaxOpen, cfg.DBMaxIdle)
	var projectList []database.Project
	if dbErr != nil {
		check("mysql", func() error { return dbErr })
	} else {
		defer db.Close()
		check("mysql", func() error { return db.PingContext(ctx) })
		check("schema version", func() error { _, err := database.CheckVersion(ctx, db); return err })
		check("mysql max_allowed_packet", func() error {
			var value int64
			if err := db.QueryRowContext(ctx, "SELECT @@GLOBAL.max_allowed_packet").Scan(&value); err != nil {
				return err
			}
			if value <= 0 || uint64(value) <= cfg.JobLogMaxBytes {
				return fmt.Errorf("max_allowed_packet=%d must be greater than OPS_JOB_LOG_MAX_BYTES=%d", value, cfg.JobLogMaxBytes)
			}
			return nil
		})
		store := database.NewStore(db)
		check("users table", func() error {
			_, err := store.CountUsers(ctx)
			return err
		})
		check("sessions table", func() error {
			var count int
			return db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&count)
		})
		check("projects table", func() error {
			items, err := store.ListProjects(ctx)
			if err == nil {
				projectList = items
			}
			return err
		})
		if pathGuard != nil {
			check("project paths and git", func() error {
				seenHosts := make(map[string]string, len(projectList))
				for index := range projectList {
					project := &projectList[index]
					if strings.TrimSpace(project.WorkspacePath) == "" {
						continue
					}
					allowMissing := project.GitEnabled
					paths, err := pathGuard.ResolveProjectPaths(project.WorkspacePath, project.CodePath, allowMissing, allowMissing)
					if err != nil {
						return fmt.Errorf("%s: %w", project.Name, err)
					}
					info, statErr := os.Stat(paths.Workspace)
					if statErr == nil {
						if !info.IsDir() {
							return fmt.Errorf("%s: 工作区不是目录", project.Name)
						}
						if err := checkWritableExistingDir(paths.Workspace); err != nil {
							return fmt.Errorf("%s: 工作区不可写: %w", project.Name, err)
						}
						if project.Mode == database.ModeManaged {
							if previous, exists := seenHosts[paths.Workspace]; exists {
								return fmt.Errorf("%s 与 %s 共用工作区 %s", previous, project.Name, paths.Workspace)
							}
							seenHosts[paths.Workspace] = project.Name
						}
						if project.GitEnabled && gitClient.IsRepository(ctx, paths.Code) {
							if ok, detail := gitClient.SafeDirectory(ctx, paths.Code); !ok {
								return fmt.Errorf("%s: Git 工作目录校验失败: %s", project.Name, detail)
							}
							remoteURL, err := gitClient.RemoteURL(ctx, paths.Code, project.GitRemote)
							if err != nil {
								return fmt.Errorf("%s: 读取 Git remote %s 失败: %w", project.Name, project.GitRemote, err)
							}
							if !git.SameRepository(remoteURL, project.GitURL) {
								return fmt.Errorf("%s: Git remote URL %q 与项目配置不一致", project.Name, remoteURL)
							}
							if err := gitClient.LSRemote(ctx, paths.Code, project.GitRemote); err != nil {
								return fmt.Errorf("%s: Git ls-remote %s 失败: %w", project.Name, project.GitRemote, err)
							}
						}
						if owner, found, walkErr := findForeignOwner(paths.Workspace); walkErr != nil {
							warn("project ownership", fmt.Errorf("%s: scan ownership: %w", project.Name, walkErr))
						} else if found {
							warn("project ownership", fmt.Errorf("%s contains path owned by another uid: %s", project.Name, owner))
						}
					} else if !os.IsNotExist(statErr) {
						return fmt.Errorf("%s: %w", project.Name, statErr)
					} else if !project.GitEnabled {
						return fmt.Errorf("%s: Git 未启用但工作区不存在", project.Name)
					}
				}
				return nil
			})
			check("project ports", func() error {
				return checkProjectPorts(ctx, cfg.Addr, projectList, dockerClient)
			})
		}
	}
	check("disk paths", func() error {
		collector := metrics.NewCollector(cfg)
		if len(collector.Disks()) == 0 {
			return errors.New("no readable OPS_DISK_PATHS")
		}
		free, err := collector.MinFree()
		if err != nil {
			return err
		}
		if free < cfg.MinFreeDisk {
			return fmt.Errorf("free disk %d is below OPS_MIN_FREE_DISK=%d", free, cfg.MinFreeDisk)
		}
		return nil
	})
	if len(problems) > 0 {
		return fmt.Errorf("doctor found %d problem(s)", len(problems))
	}
	if len(warnings) > 0 {
		fmt.Printf("doctor: all blocking checks passed with %d warning(s)\n", len(warnings))
		return nil
	}
	fmt.Println("doctor: all checks passed")
	return nil
}

func runResetPassword(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	db, err := database.Open(context.Background(), cfg.DBDSN, cfg.DBMaxOpen, cfg.DBMaxIdle)
	if err != nil {
		return err
	}
	defer db.Close()
	store := database.NewStore(db)
	username := cfg.InitialAdminUsername
	if len(args) > 0 {
		username = args[0]
	} else if value, promptErr := promptLine("管理员用户名 [" + username + "]: "); promptErr == nil && strings.TrimSpace(value) != "" {
		username = strings.TrimSpace(value)
	}
	user, err := store.GetUserByUsername(context.Background(), username)
	if err != nil {
		return fmt.Errorf("读取管理员 %s: %w", username, err)
	}
	if user.Role != database.RoleAdmin {
		return fmt.Errorf("%s 不是管理员", username)
	}
	password, err := promptPassword("新密码: ")
	if err != nil {
		return err
	}
	confirm, err := promptPassword("确认新密码: ")
	if err != nil {
		return err
	}
	if password != confirm {
		return errors.New("两次输入的密码不一致")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := store.ResetUserPassword(context.Background(), user.ID, hash); err != nil {
		return err
	}
	fmt.Println("管理员密码已重置，旧会话已失效")
	return nil
}

func prepareSchema(ctx context.Context, db *sql.DB, autoMigrate bool) error {
	if autoMigrate {
		if _, err := database.Migrate(ctx, db); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		return nil
	}
	if _, err := database.CheckVersion(ctx, db); err != nil {
		return err
	}
	return nil
}

func runCleanupLoop(ctx context.Context, store *database.Store, jobManager *jobs.Manager, done <-chan struct{}, cfg *config.Config) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		if err := database.Cleanup(cleanupCtx, store.DB, cfg.JobRetentionDays, cfg.AuditRetentionDays); err != nil {
			slog.Error("periodic database cleanup failed", "error", err)
		}
		cancel()
		jobManager.CleanupLogs()
	}
	cleanup()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			cleanup()
		}
	}
}

type instanceLock struct {
	file *os.File
}

func acquireInstanceLock(path string) (*instanceLock, error) {
	if path == "" {
		return nil, errors.New("OPS_INSTANCE_LOCK is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open instance lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("another docker-ops instance holds %s: %w", path, err)
	}
	if err := file.Truncate(0); err != nil {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
		return nil, fmt.Errorf("truncate instance lock: %w", err)
	}
	if _, err := file.WriteString(fmt.Sprintf("%d\n", os.Getpid())); err != nil {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
		return nil, fmt.Errorf("write instance lock: %w", err)
	}
	return &instanceLock{file: file}, nil
}

func (l *instanceLock) Close() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func checkWritableDir(path string) error {
	if path == "" {
		return errors.New("empty path")
	}
	if err := os.MkdirAll(path, 0o750); err != nil {
		return err
	}
	file, err := os.CreateTemp(path, ".docker-ops-check-*")
	if err != nil {
		return err
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func checkWritableExistingDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("path is not a directory")
	}
	file, err := os.CreateTemp(path, ".docker-ops-check-*")
	if err != nil {
		return err
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func dockerLogRotationConfigured() bool {
	paths := []string{"/etc/docker/daemon.json"}
	if configDir := os.Getenv("DOCKER_CONFIG"); configDir != "" {
		paths = append(paths, filepath.Join(configDir, "daemon.json"))
	} else if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".docker", "daemon.json"))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var value struct {
			LogOpts map[string]string `json:"log-opts"`
		}
		if json.Unmarshal(data, &value) != nil {
			continue
		}
		if strings.TrimSpace(value.LogOpts["max-size"]) != "" {
			return true
		}
	}
	return false
}

func checkProjectPorts(ctx context.Context, addr string, projectList []database.Project, dockerClient *docker.Client) error {
	configured := map[string]string{}
	projectNames := map[string]bool{}
	for index := range projectList {
		project := &projectList[index]
		projectNames[project.ContainerName] = true
		for _, port := range project.Ports {
			key := fmt.Sprintf("%s|%d|%s", normalizeDoctorHostIP(port.HostIP), port.Host, port.Protocol)
			if previous, exists := configured[key]; exists {
				return fmt.Errorf("host port %d/%s is configured by both %s and %s", port.Host, port.Protocol, previous, project.Name)
			}
			configured[key] = project.Name
			if portConflictsWithAddr(addr, port.HostIP, port.Host) {
				return fmt.Errorf("%s host port %d conflicts with OPS_ADDR %s", project.Name, port.Host, addr)
			}
		}
	}
	containers, err := dockerClient.ListContainers(ctx, false)
	if err != nil {
		return err
	}
	for _, item := range containers {
		if projectNames[item.Name] {
			continue
		}
		container, err := dockerClient.Inspect(ctx, item.Name)
		if err != nil {
			continue
		}
		for _, actual := range container.Ports {
			for index := range projectList {
				for _, desired := range projectList[index].Ports {
					if actual.HostPort == desired.Host && actual.Protocol == desired.Protocol && doctorIPOverlap(actual.HostIP, desired.HostIP) {
						return fmt.Errorf("host port %d/%s is used by running container %s", desired.Host, desired.Protocol, item.Name)
					}
				}
			}
		}
	}
	return nil
}

func portConflictsWithAddr(addr, hostIP string, hostPort int) bool {
	platformHost, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	platformPort, err := strconv.Atoi(portText)
	if err != nil || platformPort != hostPort {
		return false
	}
	return doctorIPOverlap(platformHost, hostIP)
}

func doctorIPOverlap(left, right string) bool {
	if left == "" || right == "" || left == "0.0.0.0" || right == "0.0.0.0" || left == "::" || right == "::" {
		return true
	}
	return left == right
}

func normalizeDoctorHostIP(value string) string {
	if value == "0.0.0.0" || value == "::" {
		return ""
	}
	return value
}

func findForeignOwner(root string) (string, bool, error) {
	euid := os.Geteuid()
	if euid == 0 {
		return "", false, nil
	}
	found := ""
	count := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && info.Name() == ".git" {
			return filepath.SkipDir
		}
		count++
		if count > 5000 {
			return filepath.SkipAll
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok && int(stat.Uid) != euid {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return found, found != "", nil
}

func checkOptionalReadable(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("path is a directory")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	_, readErr := io.ReadAtLeast(file, make([]byte, 1), 1)
	_ = file.Close()
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return readErr
	}
	return nil
}

func promptLine(prompt string) (string, error) {
	fmt.Print(prompt)
	reader := bufio.NewReader(os.Stdin)
	value, err := reader.ReadString('\n')
	return strings.TrimSpace(value), err
}

func promptPassword(prompt string) (string, error) {
	fmt.Print(prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		value, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return string(value), err
	}
	reader := bufio.NewReader(os.Stdin)
	value, err := reader.ReadString('\n')
	return strings.TrimSpace(value), err
}
