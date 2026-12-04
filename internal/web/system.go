package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// GET /api/system: this Mac's RAM, CPU, disk and thermal state from built-in macOS commands (no root, no installs).
// CPU and GPU temperature come from macmon (sudoless, Homebrew) when it is installed, else null. thermal is the
// pmset thermal state, a labeled substitute.

type sysUsage struct {
	TotalGB float64 `json:"totalGB"`
	UsedGB  float64 `json:"usedGB"`
	Percent float64 `json:"percent"`
}

type sysStats struct {
	RAM  sysUsage `json:"ram"`
	Disk sysUsage `json:"disk"`
	CPU  struct {
		Percent float64 `json:"percent"`
		Cores   int     `json:"cores"`
	} `json:"cpu"`
	TempC    *float64 `json:"tempC"`
	GPUTempC *float64 `json:"gpuTempC"`
	Thermal  string   `json:"thermal"`
}

var (
	pageSizeRe = regexp.MustCompile(`page size of (\d+) bytes`)
	pagesRe    = regexp.MustCompile(`Pages (free|inactive|speculative):\s+(\d+)\.`)
	cpuRe      = regexp.MustCompile(`CPU usage: ([\d.]+)% user, ([\d.]+)% sys`)
	speedRe    = regexp.MustCompile(`CPU_Speed_Limit\s*=\s*(\d+)`)
)

// parseSysctl reads `sysctl -n hw.memsize hw.ncpu`: bytes, then the CPU count.
func parseSysctl(out string) (uint64, int, error) {
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("sysctl: unexpected %q", out)
	}
	mem, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil || mem == 0 {
		return 0, 0, fmt.Errorf("sysctl: bad memsize %q", f[0])
	}
	cores, err := strconv.Atoi(f[1])
	if err != nil || cores < 1 {
		return 0, 0, fmt.Errorf("sysctl: bad ncpu %q", f[1])
	}
	return mem, cores, nil
}

// parseMemUsed: used = total minus free, inactive and speculative pages (what macOS counts as available).
func parseMemUsed(vm string, total uint64) (uint64, error) {
	m := pageSizeRe.FindStringSubmatch(vm)
	pages := pagesRe.FindAllStringSubmatch(vm, -1)
	if m == nil || len(pages) != 3 {
		return 0, errors.New("vm_stat: no page counts")
	}
	page, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return 0, err
	}
	var avail uint64
	for _, p := range pages {
		n, err := strconv.ParseUint(p[2], 10, 64)
		if err != nil {
			return 0, err
		}
		avail += n * page
	}
	if avail > total {
		avail = total
	}
	return total - avail, nil
}

// parseCPU returns user+sys percent from the last sample in `top -l 2` (the first sample is since boot).
func parseCPU(top string) (float64, error) {
	ms := cpuRe.FindAllStringSubmatch(top, -1)
	if len(ms) == 0 {
		return 0, errors.New("top: no CPU usage line")
	}
	last := ms[len(ms)-1]
	user, err1 := strconv.ParseFloat(last[1], 64)
	sys, err2 := strconv.ParseFloat(last[2], 64)
	if err1 != nil || err2 != nil {
		return 0, errors.New("top: bad CPU usage")
	}
	return user + sys, nil
}

// parseThermal reads `pmset -g therm`: "throttled" when the CPU speed limit is below 100, else "nominal".
func parseThermal(pm string) string {
	if m := speedRe.FindStringSubmatch(pm); m != nil {
		if v, _ := strconv.Atoi(m[1]); v < 100 {
			return "throttled"
		}
	}
	return "nominal"
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }
func gb(b uint64) float64      { return round1(float64(b) / (1 << 30)) }
func pct(part, whole uint64) float64 {
	return round1(float64(part) / float64(whole) * 100)
}

func diskUsage(path string) (sysUsage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return sysUsage{}, err
	}
	bs := uint64(st.Bsize)
	total := st.Blocks * bs
	used := (st.Blocks - st.Bfree) * bs
	avail := st.Bavail * bs
	if used+avail == 0 {
		return sysUsage{}, errors.New("statfs: empty volume")
	}
	return sysUsage{TotalGB: gb(total), UsedGB: gb(used), Percent: pct(used, used+avail)}, nil
}

// runCmd runs a built-in command with a timeout and returns its stdout.
func runCmd(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func collectSystem() (sysStats, error) {
	var st sysStats
	sc, err := runCmd("sysctl", "-n", "hw.memsize", "hw.ncpu")
	if err != nil {
		return st, err
	}
	total, cores, err := parseSysctl(sc)
	if err != nil {
		return st, err
	}
	vm, err := runCmd("vm_stat")
	if err != nil {
		return st, err
	}
	used, err := parseMemUsed(vm, total)
	if err != nil {
		return st, err
	}
	top, err := runCmd("top", "-l", "2", "-s", "1", "-n", "0")
	if err != nil {
		return st, err
	}
	cpu, err := parseCPU(top)
	if err != nil {
		return st, err
	}
	disk, err := diskUsage("/")
	if err != nil {
		return st, err
	}
	st.RAM = sysUsage{TotalGB: gb(total), UsedGB: gb(used), Percent: pct(used, total)}
	st.Disk = disk
	st.CPU.Percent = round1(cpu)
	st.CPU.Cores = cores
	st.Thermal = "unknown"
	if pm, err := runCmd("pmset", "-g", "therm"); err == nil {
		st.Thermal = parseThermal(pm)
	}
	st.TempC, st.GPUTempC = macmonTemps()
	return st, nil
}

// macmonTemps reads CPU and GPU temperature (°C) from macmon; nil when it is absent or fails.
// The server PATH may lack Homebrew, so /opt/homebrew/bin is the fallback.
func macmonTemps() (*float64, *float64) {
	bin := "macmon"
	if _, err := exec.LookPath(bin); err != nil {
		bin = "/opt/homebrew/bin/macmon"
	}
	out, err := runCmd(bin, "pipe", "-s", "1")
	if err != nil {
		return nil, nil
	}
	return parseMacmonTemps(out)
}

// parseMacmonTemps reads temp.cpu_temp_avg and temp.gpu_temp_avg from one `macmon pipe` JSON line.
func parseMacmonTemps(out string) (*float64, *float64) {
	var m struct {
		Temp struct {
			CPU *float64 `json:"cpu_temp_avg"`
			GPU *float64 `json:"gpu_temp_avg"`
		} `json:"temp"`
	}
	if json.Unmarshal([]byte(out), &m) != nil {
		return nil, nil
	}
	return roundPtr(m.Temp.CPU), roundPtr(m.Temp.GPU)
}

func roundPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := round1(*p)
	return &v
}

// The panel polls every few seconds; a short cache keeps several panes or tabs from each running top.
var sysCache struct {
	sync.Mutex
	at  time.Time
	st  sysStats
	err error
}

func systemStatsCached() (sysStats, error) {
	c := &sysCache
	c.Lock()
	defer c.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < 3*time.Second {
		return c.st, c.err
	}
	c.st, c.err = collectSystem()
	c.at = time.Now()
	return c.st, c.err
}

func (s *server) system(w http.ResponseWriter, r *http.Request) {
	st, err := systemStatsCached()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, st)
}
