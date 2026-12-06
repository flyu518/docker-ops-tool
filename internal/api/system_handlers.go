package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/metrics"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleSystem(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	var host *metrics.Host
	var hostErr error
	var projectCount int64
	var projectErr error
	var projects []database.Project
	var running int
	var containers []docker.Container
	var dockerErr error
	var version string
	var versionErr error
	var disks []metrics.Disk

	var wg sync.WaitGroup
	wg.Add(5)
	go func() {
		defer wg.Done()
		host, hostErr = s.metrics.HostSnapshot(ctx)
	}()
	go func() {
		defer wg.Done()
		disks = s.metrics.Disks()
	}()
	go func() {
		defer wg.Done()
		projects, projectErr = s.store.ListProjects(ctx)
		if projectErr == nil {
			projectCount = int64(len(projects))
		}
	}()
	go func() {
		defer wg.Done()
		var err error
		containers, err = s.docker.ListContainers(ctx, false)
		dockerErr = err
		if err == nil {
			running = len(containers)
		}
	}()
	go func() {
		defer wg.Done()
		version, versionErr = s.docker.Version(ctx)
	}()
	wg.Wait()

	projectRunning := 0
	if dockerErr == nil && projectErr == nil {
		projectRunning = countProjectContainers(projects, containers)
	}
	dockerInfo := gin.H{"version": version}
	var dockerErrors []string
	if dockerErr != nil {
		dockerErrors = append(dockerErrors, "容器列表: "+dockerErr.Error())
	}
	if versionErr != nil {
		dockerErrors = append(dockerErrors, "版本: "+versionErr.Error())
	}
	if len(dockerErrors) > 0 {
		dockerInfo["error"] = strings.Join(dockerErrors, "; ")
	}

	response := gin.H{
		"host":                host,
		"disks":               disks,
		"projectCount":        projectCount,
		"runningCount":        projectRunning,
		"projectRunningCount": projectRunning,
		"hostRunningCount":    running,
		"docker":              dockerInfo,
	}
	if hostErr != nil {
		response["hostError"] = hostErr.Error()
	}
	if projectErr != nil {
		response["projectError"] = projectErr.Error()
	}
	c.JSON(http.StatusOK, response)
}

func countProjectContainers(projects []database.Project, containers []docker.Container) int {
	projectNames := make(map[string]struct{}, len(projects))
	for _, project := range projects {
		projectNames[project.ContainerName] = struct{}{}
	}
	count := 0
	for _, container := range containers {
		if _, ok := projectNames[container.Name]; ok {
			count++
		}
	}
	return count
}

func (s *Server) handleSystemDisk(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": s.metrics.Disks()})
}

func (s *Server) handleListAudit(c *gin.Context) {
	options, ok := databaseListOptions(c)
	if !ok {
		return
	}
	page, err := s.store.ListAudit(c.Request.Context(), options)
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "list_audit_failed", "读取审计记录失败", nil)
		return
	}
	c.JSON(http.StatusOK, page)
}
