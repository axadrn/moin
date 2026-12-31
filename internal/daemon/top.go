package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const minCPUSample = 200 * time.Millisecond

var dockerVolumesDir = "/var/lib/docker/volumes"

type ServerTop struct {
	Server      string    `json:"server"`
	At          time.Time `json:"at"`
	CPU         float64   `json:"cpu"`
	CPUs        int       `json:"cpus"`
	Load1       float64   `json:"load1"`
	MemUsed     int64     `json:"mem_used"`
	MemTotal    int64     `json:"mem_total"`
	MemPercent  float64   `json:"mem_percent"`
	DiskUsed    int64     `json:"disk_used"`
	DiskTotal   int64     `json:"disk_total"`
	DiskPercent float64   `json:"disk_percent"`
	Apps        []AppTop  `json:"apps"`
}

type AppTop struct {
	Name       string  `json:"name"`
	Containers int     `json:"containers"`
	CPU        float64 `json:"cpu"`
	MemUsed    int64   `json:"mem_used"`
	MemLimit   int64   `json:"mem_limit"`
	MemPercent float64 `json:"mem_percent"`
	DiskUsed   int64   `json:"disk_used"`
}

func StatsStreamOnServer(ctx context.Context, dir string, out io.Writer, every time.Duration) error {
	encoder := json.NewEncoder(out)
	for {
		if err := encoder.Encode(TopOnServer(ctx, dir)); err != nil {
			return err
		}
		timer := time.NewTimer(every)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func TopOnServer(ctx context.Context, dir string) ServerTop {
	config, _ := readConfig()
	config = named(config)
	top := ServerTop{
		Server: config.Name,
		At:     time.Now().UTC(),
		CPUs:   runtime.NumCPU(),
		Apps:   []AppTop{},
	}
	stat1, ok1 := readProcStat()
	sampleAt := time.Now()
	fillHostStats(dir, &top)
	top.Apps = appTops(ctx, newApps(dir), top.MemTotal)
	if ok1 {
		top.CPU = sampleCPUPercent(ctx, stat1, sampleAt)
	}
	return top
}

func fillHostStats(dir string, top *ServerTop) {
	if body, err := os.ReadFile("/proc/meminfo"); err == nil {
		if used, total, ok := parseMemInfo(string(body)); ok {
			top.MemUsed = used
			top.MemTotal = total
			top.MemPercent = percentOf(float64(used), float64(total))
		}
	}
	if body, err := os.ReadFile("/proc/loadavg"); err == nil {
		if load, ok := parseLoadAvg(string(body)); ok {
			top.Load1 = load
		}
	}
	if used, total, ok := diskUsage(dir); ok {
		top.DiskUsed = used
		top.DiskTotal = total
		top.DiskPercent = percentOf(float64(used), float64(total))
	}
}

func sampleCPUPercent(ctx context.Context, before procStat, started time.Time) float64 {
	if wait := minCPUSample - time.Since(started); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	after, ok := readProcStat()
	if !ok {
		return 0
	}
	return cpuPercent(before, after)
}

func appTops(ctx context.Context, a *apps, hostMemTotal int64) []AppTop {
	names, known := deployedApps(a)
	byContainer, ids := runningContainers(ctx, a, known)
	stats := fetchContainerStats(ctx, a, ids)
	byApp := make(map[string]*AppTop, len(names))
	for _, name := range names {
		byApp[name] = &AppTop{
			Name:     name,
			DiskUsed: appDiskUsedCached(a.appDir(name), name),
		}
	}
	for id, app := range byContainer {
		entry := byApp[app]
		if entry == nil {
			continue
		}
		entry.Containers++
		if stat, ok := stats[id]; ok {
			entry.CPU += stat.cpu
			entry.MemUsed += stat.memUsed
			entry.MemLimit += stat.memLimit
		}
	}
	list := make([]AppTop, 0, len(names))
	for _, name := range names {
		entry := byApp[name]
		entry.CPU = round1(entry.CPU)
		if hostMemTotal > 0 && entry.MemLimit > hostMemTotal {
			entry.MemLimit = hostMemTotal
		}
		if entry.MemLimit > 0 {
			entry.MemPercent = percentOf(float64(entry.MemUsed), float64(entry.MemLimit))
		}
		list = append(list, *entry)
	}
	slices.SortFunc(list, func(a, b AppTop) int {
		if order := cmp.Compare(b.CPU, a.CPU); order != 0 {
			return order
		}
		if order := cmp.Compare(b.MemUsed, a.MemUsed); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return list
}

func deployedApps(a *apps) ([]string, map[string]bool) {
	var names []string
	known := map[string]bool{}
	for _, name := range a.names() {
		if a.current(name) > 0 {
			names = append(names, name)
			known[name] = true
		}
	}
	return names, known
}

func fetchContainerStats(ctx context.Context, a *apps, ids []string) map[string]containerStat {
	if len(ids) == 0 {
		return nil
	}
	args := append([]string{"stats", "--no-stream", "--format", "{{.ID}}\t{{.CPUPerc}}\t{{.MemUsage}}"}, ids...)
	out, err := a.output(ctx, "docker", args...)
	if err != nil {
		return nil
	}
	return parseDockerStats(out)
}

func runningContainers(ctx context.Context, a *apps, known map[string]bool) (map[string]string, []string) {
	out, err := a.output(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project", "--format", `{{.ID}} {{.Label "com.docker.compose.project"}}`)
	if err != nil {
		return nil, nil
	}
	byContainer := map[string]string{}
	var ids []string
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) != 2 || !known[fields[1]] {
			continue
		}
		byContainer[fields[0]] = fields[1]
		ids = append(ids, fields[0])
	}
	return byContainer, ids
}

var (
	diskCacheMu    sync.Mutex
	diskCache      = map[string]diskCacheEntry{}
	diskCacheEvery = 5 * time.Minute
)

type diskCacheEntry struct {
	used int64
	at   time.Time
}

func appDiskUsedCached(appDir, app string) int64 {
	diskCacheMu.Lock()
	entry, ok := diskCache[appDir]
	diskCacheMu.Unlock()
	if ok && time.Since(entry.at) < diskCacheEvery {
		return entry.used
	}
	used := appDiskUsed(appDir, app)
	diskCacheMu.Lock()
	diskCache[appDir] = diskCacheEntry{used: used, at: time.Now()}
	diskCacheMu.Unlock()
	return used
}

func appDiskUsed(appDir, app string) int64 {
	total := dirSize(appDir)
	matches, _ := filepath.Glob(filepath.Join(dockerVolumesDir, app+"_*", "_data"))
	for _, match := range matches {
		total += dirSize(match)
	}
	return total
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

type procStat struct {
	idle  uint64
	total uint64
}

func readProcStat() (procStat, bool) {
	body, err := os.ReadFile("/proc/stat")
	if err != nil {
		return procStat{}, false
	}
	return parseProcStat(string(body))
}

func parseProcStat(text string) (procStat, bool) {
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) >= 5 && fields[0] == "cpu" {
			return parseCPUFields(fields[1:min(len(fields), 9)])
		}
	}
	return procStat{}, false
}

func parseCPUFields(fields []string) (procStat, bool) {
	var total uint64
	values := make([]uint64, 0, len(fields))
	for _, field := range fields {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return procStat{}, false
		}
		values = append(values, n)
		total += n
	}
	idle := values[3]
	if len(values) > 4 {
		idle += values[4]
	}
	return procStat{idle: idle, total: total}, true
}

func cpuPercent(before, after procStat) float64 {
	if after.total <= before.total {
		return 0
	}
	totalDelta := after.total - before.total
	var idleDelta uint64
	if after.idle > before.idle {
		idleDelta = after.idle - before.idle
	}
	if idleDelta >= totalDelta {
		return 0
	}
	return percentOf(float64(totalDelta-idleDelta), float64(totalDelta))
}

func parseMemInfo(text string) (used, total int64, ok bool) {
	var memTotal, memAvailable, memFree int64
	var hasTotal, hasAvailable, hasFree bool
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || value < 0 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memTotal, hasTotal = value*1024, true
		case "MemAvailable:":
			memAvailable, hasAvailable = value*1024, true
		case "MemFree:":
			memFree, hasFree = value*1024, true
		}
	}
	if !hasTotal || memTotal <= 0 {
		return 0, 0, false
	}
	var avail int64
	switch {
	case hasAvailable:
		avail = memAvailable
	case hasFree:
		avail = memFree
	default:
		return 0, 0, false
	}
	return max(memTotal-avail, 0), memTotal, true
}

func parseLoadAvg(text string) (float64, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return 0, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	return value, true
}

func diskUsage(dir string) (used, total int64, ok bool) {
	var stat syscall.Statfs_t
	if syscall.Statfs(dir, &stat) != nil || stat.Blocks == 0 || int64(stat.Bsize) <= 0 {
		return 0, 0, false
	}
	blockSize := uint64(stat.Bsize)
	totalBytes := stat.Blocks * blockSize
	var usedBlocks uint64
	if stat.Blocks > stat.Bavail {
		usedBlocks = stat.Blocks - stat.Bavail
	}
	return int64(usedBlocks * blockSize), int64(totalBytes), true
}

type containerStat struct {
	cpu      float64
	memUsed  int64
	memLimit int64
}

func parseDockerStats(text string) map[string]containerStat {
	stats := map[string]containerStat{}
	for line := range strings.Lines(text) {
		if id, entry, ok := parseDockerStatLine(line); ok {
			stats[id] = entry
		}
	}
	return stats
}

func parseDockerStatLine(line string) (string, containerStat, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", containerStat{}, false
	}
	parts := strings.Split(line, "\t")
	if len(parts) != 3 {
		return "", containerStat{}, false
	}
	id := strings.TrimSpace(parts[0])
	if id == "" {
		return "", containerStat{}, false
	}
	var entry containerStat
	cpuText := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[1]), "%"))
	if cpu, err := strconv.ParseFloat(cpuText, 64); err == nil && !math.IsNaN(cpu) && !math.IsInf(cpu, 0) && cpu >= 0 {
		entry.cpu = cpu
	}
	if usedText, limitText, ok := strings.Cut(parts[2], "/"); ok {
		if used, ok := parseSize(usedText); ok {
			entry.memUsed = used
		}
		if limit, ok := parseSize(limitText); ok {
			entry.memLimit = limit
		}
	}
	return id, entry, true
}

var sizeUnits = map[string]float64{
	"":    1,
	"B":   1,
	"KiB": 1024,
	"MiB": 1024 * 1024,
	"GiB": 1024 * 1024 * 1024,
	"TiB": 1024 * 1024 * 1024 * 1024,
	"PiB": 1024 * 1024 * 1024 * 1024 * 1024,
	"kB":  1e3,
	"KB":  1e3,
	"MB":  1e6,
	"GB":  1e9,
	"TB":  1e12,
	"PB":  1e15,
}

func parseSize(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	if text == "" || text == "--" {
		return 0, false
	}
	cut := 0
	for cut < len(text) && (text[cut] >= '0' && text[cut] <= '9' || text[cut] == '.') {
		cut++
	}
	if cut == 0 {
		return 0, false
	}
	value, err := strconv.ParseFloat(text[:cut], 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	factor, ok := sizeUnits[strings.TrimSpace(text[cut:])]
	if !ok {
		return 0, false
	}
	return int64(math.Round(value * factor)), true
}

func percentOf(part, whole float64) float64 {
	if whole <= 0 || part <= 0 {
		return 0
	}
	return round1(part * 100 / whole)
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}
