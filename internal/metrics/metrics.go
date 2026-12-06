package metrics

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"docker-ops-tool/internal/config"
)

// Host is a point-in-time host metrics sample.
type Host struct {
	OS          string    `json:"os"`
	Arch        string    `json:"arch"`
	CPUPerc     float64   `json:"cpuPerc"`
	MemUsed     uint64    `json:"memUsed"`
	MemTotal    uint64    `json:"memTotal"`
	MemPerc     float64   `json:"memPerc"`
	Load1       float64   `json:"load1"`
	Load5       float64   `json:"load5"`
	Load15      float64   `json:"load15"`
	CollectedAt time.Time `json:"collectedAt"`
}

// Disk is a filesystem usage sample.
type Disk struct {
	Path    string  `json:"path"`
	Total   uint64  `json:"total"`
	Free    uint64  `json:"free"`
	Used    uint64  `json:"used"`
	Percent float64 `json:"percent"`
}

// Collector caches expensive host samples for a few seconds.
type Collector struct {
	cfg        *config.Config
	mu         sync.Mutex
	cached     *Host
	expires    time.Time
	refreshing bool
}

// NewCollector creates a metrics collector.
func NewCollector(cfg *config.Config) *Collector {
	return &Collector{cfg: cfg}
}

// HostSnapshot returns a cached host sample.
func (c *Collector) HostSnapshot(ctx context.Context) (*Host, error) {
	c.mu.Lock()
	if c.cached != nil {
		copyHost := *c.cached
		if time.Now().After(c.expires) && !c.refreshing {
			c.refreshing = true
			go c.refresh()
		}
		c.mu.Unlock()
		return &copyHost, nil
	}
	c.mu.Unlock()
	host, err := collectHost(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cached = host
	c.expires = time.Now().Add(10 * time.Second)
	c.mu.Unlock()
	copyHost := *host
	return &copyHost, nil
}

func (c *Collector) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := collectHost(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	if err != nil {
		c.expires = time.Now().Add(5 * time.Second)
		return
	}
	c.cached = host
	c.expires = time.Now().Add(10 * time.Second)
}

// Disks returns usage for every configured path.
func (c *Collector) Disks() []Disk {
	result := make([]Disk, 0, len(c.cfg.DiskPaths))
	for _, path := range c.cfg.DiskPaths {
		var stat syscall.Statfs_t
		if err := syscall.Statfs(path, &stat); err != nil {
			continue
		}
		total := uint64(stat.Blocks) * uint64(stat.Bsize)
		free := uint64(stat.Bavail) * uint64(stat.Bsize)
		used := total - free
		percent := 0.0
		if total > 0 {
			percent = float64(used) / float64(total) * 100
		}
		result = append(result, Disk{Path: path, Total: total, Free: free, Used: used, Percent: percent})
	}
	return result
}

// MinFree reports the smallest free space among configured paths.
func (c *Collector) MinFree() (uint64, error) {
	disks := c.Disks()
	if len(disks) == 0 {
		return 0, errors.New("no readable disk paths")
	}
	min := disks[0].Free
	for _, disk := range disks[1:] {
		if disk.Free < min {
			min = disk.Free
		}
	}
	return min, nil
}

func collectHost(ctx context.Context) (*Host, error) {
	host := &Host{OS: runtime.GOOS, Arch: runtime.GOARCH, CollectedAt: time.Now()}
	if runtime.GOOS == "linux" {
		cpu, err := linuxCPU(ctx)
		if err == nil {
			host.CPUPerc = cpu
		}
		if used, total, err := linuxMemory(); err == nil {
			host.MemUsed, host.MemTotal = used, total
			host.MemPerc = percent(used, total)
		}
		if load, err := linuxLoad(); err == nil {
			host.Load1, host.Load5, host.Load15 = load[0], load[1], load[2]
		}
		return host, nil
	}
	if runtime.GOOS == "darwin" {
		if cpu, err := darwinCPU(ctx); err == nil {
			host.CPUPerc = cpu
		}
		if used, total, err := darwinMemory(ctx); err == nil {
			host.MemUsed, host.MemTotal = used, total
			host.MemPerc = percent(used, total)
		}
		if load, err := darwinLoad(ctx); err == nil {
			host.Load1, host.Load5, host.Load15 = load[0], load[1], load[2]
		}
		return host, nil
	}
	return host, nil
}

func linuxCPU(ctx context.Context) (float64, error) {
	first, err := readCPUStat()
	if err != nil {
		return 0, err
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	second, err := readCPUStat()
	if err != nil {
		return 0, err
	}
	total := second.total - first.total
	idle := second.idle - first.idle
	if total <= 0 {
		return 0, errors.New("no CPU delta")
	}
	return float64(total-idle) / float64(total) * 100, nil
}

type cpuStat struct {
	total uint64
	idle  uint64
}

func readCPUStat() (cpuStat, error) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cpuStat{}, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return cpuStat{}, errors.New("empty /proc/stat")
	}
	fields := strings.Fields(scanner.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuStat{}, errors.New("invalid /proc/stat")
	}
	var values []uint64
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuStat{}, err
		}
		values = append(values, value)
	}
	result := cpuStat{}
	for _, value := range values {
		result.total += value
	}
	result.idle = values[3]
	if len(values) > 4 {
		result.idle += values[4]
	}
	return result, nil
}

func linuxMemory() (uint64, uint64, error) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	values := map[string]uint64{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value * 1024
		}
	}
	total := values["MemTotal"]
	free := values["MemFree"]
	available := values["MemAvailable"]
	if total == 0 {
		return 0, 0, errors.New("MemTotal missing")
	}
	if available == 0 {
		available = free + values["Buffers"] + values["Cached"]
	}
	return total - available, total, nil
}

func linuxLoad() ([3]float64, error) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return [3]float64{}, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return [3]float64{}, errors.New("invalid /proc/loadavg")
	}
	var result [3]float64
	for i := 0; i < 3; i++ {
		value, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return [3]float64{}, err
		}
		result[i] = value
	}
	return result, nil
}

func darwinCPU(ctx context.Context) (float64, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "top", "-l", "1", "-n", "0", "-s", "0").Output()
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "CPU usage:") {
			continue
		}
		parts := strings.Split(line, ",")
		for _, part := range parts {
			if strings.Contains(part, "idle") {
				fields := strings.Fields(part)
				for _, field := range fields {
					if strings.HasSuffix(field, "%") {
						idle, err := strconv.ParseFloat(strings.TrimSuffix(field, "%"), 64)
						if err == nil {
							return 100 - idle, nil
						}
					}
				}
			}
		}
	}
	return 0, errors.New("CPU usage not found")
}

func darwinMemory(ctx context.Context) (uint64, uint64, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return 0, 0, err
	}
	total, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, 0, err
	}
	vmCtx, vmCancel := context.WithTimeout(ctx, 2*time.Second)
	defer vmCancel()
	vmOut, err := exec.CommandContext(vmCtx, "vm_stat").Output()
	if err != nil {
		return 0, total, nil
	}
	pageSize := uint64(4096)
	freePages := uint64(0)
	inactivePages := uint64(0)
	speculative := uint64(0)
	for _, line := range strings.Split(string(vmOut), "\n") {
		if strings.Contains(line, "page size of") {
			fields := strings.Fields(line)
			for i, field := range fields {
				if field == "of" && i+1 < len(fields) {
					value := strings.TrimSuffix(fields[i+1], ".")
					parsed, err := strconv.ParseUint(value, 10, 64)
					if err == nil {
						pageSize = parsed
					}
				}
			}
		}
		if strings.HasPrefix(line, "Pages free:") {
			freePages = parseVMPage(line)
		}
		if strings.HasPrefix(line, "Pages inactive:") {
			inactivePages = parseVMPage(line)
		}
		if strings.HasPrefix(line, "Pages speculative:") {
			speculative = parseVMPage(line)
		}
	}
	available := (freePages + inactivePages + speculative) * pageSize
	if available > total {
		available = total
	}
	return total - available, total, nil
}

func parseVMPage(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return 0
	}
	value := strings.TrimSuffix(fields[len(fields)-1], ".")
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func darwinLoad(ctx context.Context) ([3]float64, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return [3]float64{}, err
	}
	text := strings.Trim(strings.TrimSpace(string(out)), "{}")
	fields := strings.Fields(text)
	if len(fields) < 3 {
		return [3]float64{}, errors.New("invalid vm.loadavg")
	}
	var result [3]float64
	for i := 0; i < 3; i++ {
		value, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return [3]float64{}, err
		}
		result[i] = value
	}
	return result, nil
}

func percent(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}
