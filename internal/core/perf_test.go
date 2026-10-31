package core

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The resource study. It is not part of the ordinary suite: it converts the
// owner's real corpus several times over, which takes minutes.
//
//	go test ./internal/core -run TestResourceStudy -perf -timeout 30m
//
// Every configuration runs in a process of its own. Peak RSS is a high-water
// mark that never comes back down, so two configurations measured in one
// process would report the larger of the two twice.
var perfFlag = flag.Bool("perf", false, "run the resource study")

// perfCorpus is the owner's real manga, kept in the working tree for exactly
// this. Synthetic pages compress nothing like real scans.
const perfCorpus = "../../Omoide Emanon/omoide_emanon_part1_[kumo]"

type perfResult struct {
	Config   string  `json:"config"`
	Wall     float64 `json:"wall_s"`
	UserCPU  float64 `json:"user_s"`
	SysCPU   float64 `json:"sys_s"`
	PeakRSS  int64   `json:"peak_rss_kb"`
	Pages    int     `json:"pages"`
	Output   int64   `json:"output_bytes"`
	GCCycles uint32  `json:"gc_cycles"`
	GCPause  float64 `json:"gc_pause_ms"`
	Err      string  `json:"err,omitempty"`
}

type perfConfig struct {
	name     string
	workers  int
	profile  Profile
	gogc     string // GOGC, empty for the default
	memLimit string // GOMEMLIMIT, empty for none
}

func TestResourceStudy(t *testing.T) {
	if !*perfFlag {
		t.Skip("resource study: pass -perf to run it")
	}
	if _, err := os.Stat(perfCorpus); err != nil {
		t.Skipf("the real corpus is not in the working tree: %v", err)
	}

	cpus := runtime.NumCPU()
	configs := []perfConfig{}

	// How parallelism trades throughput against footprint, on the profile
	// that does the most work per page.
	for _, w := range []int{1, 2, 4, 6, 8, cpus} {
		configs = append(configs, perfConfig{
			name: fmt.Sprintf("compact/workers=%d", w), workers: w, profile: ProfileCompact,
		})
	}
	// The same sweep where the work is a passthrough, to separate the cost of
	// encoding from the cost of assembling the PDF.
	for _, w := range []int{1, 4, 8} {
		configs = append(configs, perfConfig{
			name: fmt.Sprintf("original/workers=%d", w), workers: w, profile: ProfileOriginal,
		})
	}
	// What the garbage collector's headroom is worth, at a fixed parallelism.
	for _, gogc := range []string{"50", "200", "400"} {
		configs = append(configs, perfConfig{
			name: "compact/workers=4/GOGC=" + gogc, workers: 4, profile: ProfileCompact, gogc: gogc,
		})
	}
	// A soft limit is the mechanism that keeps a machine with little memory
	// usable: the collector works harder instead of the heap growing.
	for _, lim := range []string{"1GiB", "512MiB", "256MiB"} {
		configs = append(configs, perfConfig{
			name: "compact/workers=4/GOMEMLIMIT=" + lim, workers: 4, profile: ProfileCompact, memLimit: lim,
		})
		configs = append(configs, perfConfig{
			name: "compact/workers=8/GOMEMLIMIT=" + lim, workers: 8, profile: ProfileCompact, memLimit: lim,
		})
	}

	results := make([]perfResult, 0, len(configs))
	for _, c := range configs {
		r := runPerfChild(t, c)
		results = append(results, r)
		t.Logf("%-38s %6.2fs  %5.0f pg/s  peak %6.1f MB  cpu %5.2fs  gc %3d (%.0f ms)%s",
			r.Config, r.Wall, float64(r.Pages)/r.Wall, float64(r.PeakRSS)/1024,
			r.UserCPU+r.SysCPU, r.GCCycles, r.GCPause, errNote(r.Err))
	}

	report(t, results)
}

func errNote(s string) string {
	if s == "" {
		return ""
	}
	return "  FAILED: " + s
}

// runPerfChild re-executes this test binary with one configuration to measure
// and reads the measurement back off its stdout.
func runPerfChild(t *testing.T, c perfConfig) perfResult {
	t.Helper()
	out := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=TestResourceStudyChild", "-test.timeout=20m")
	cmd.Env = append(os.Environ(),
		"PERF_CHILD=1",
		"PERF_WORKERS="+strconv.Itoa(c.workers),
		"PERF_PROFILE="+c.profile.String(),
		"PERF_OUT="+out,
	)
	if c.gogc != "" {
		cmd.Env = append(cmd.Env, "GOGC="+c.gogc)
	}
	if c.memLimit != "" {
		cmd.Env = append(cmd.Env, "GOMEMLIMIT="+c.memLimit)
	}
	cmd.Stderr = os.Stderr

	stdout, err := cmd.Output()
	if err != nil {
		return perfResult{Config: c.name, Err: err.Error()}
	}
	r := perfResult{Config: c.name}
	for _, line := range strings.Split(string(stdout), "\n") {
		if !strings.HasPrefix(line, "PERF ") {
			continue
		}
		if err := json.Unmarshal([]byte(line[5:]), &r); err != nil {
			t.Fatalf("%s: unreadable measurement: %v", c.name, err)
		}
		r.Config = c.name
		return r
	}
	return perfResult{Config: c.name, Err: "the child reported no measurement"}
}

// TestResourceStudyChild performs one measured conversion. It does nothing
// unless the parent set PERF_CHILD, so an ordinary test run skips it.
func TestResourceStudyChild(t *testing.T) {
	if os.Getenv("PERF_CHILD") == "" {
		t.Skip("child of the resource study")
	}
	workers, _ := strconv.Atoi(os.Getenv("PERF_WORKERS"))
	prof, _ := ParseProfile(os.Getenv("PERF_PROFILE"))

	plan, err := Scan(context.Background(), perfCorpus)
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = os.Getenv("PERF_OUT")
	plan.SelectAll()

	// The peak is measured over the conversion, not over the test binary's
	// own start-up.
	resetPeakRSS()
	var before debug.GCStats
	debug.ReadGCStats(&before)

	start := time.Now()
	res, err := Convert(context.Background(), plan, Options{Profile: prof, Workers: workers})
	wall := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}

	var after debug.GCStats
	debug.ReadGCStats(&after)
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)

	out, _ := json.Marshal(perfResult{
		Wall:     wall.Seconds(),
		UserCPU:  time.Duration(ru.Utime.Nano()).Seconds(),
		SysCPU:   time.Duration(ru.Stime.Nano()).Seconds(),
		PeakRSS:  peakRSS(),
		Pages:    res.Pages(),
		Output:   res.OutputBytes,
		GCCycles: uint32(after.NumGC - before.NumGC),
		GCPause:  float64((after.PauseTotal - before.PauseTotal).Microseconds()) / 1000,
	})
	fmt.Println("PERF " + string(out))
}

// peakRSS reads the kernel's high-water mark for this process.
func peakRSS() int64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if !strings.HasPrefix(sc.Text(), "VmHWM:") {
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			n, _ := strconv.ParseInt(fields[1], 10, 64)
			return n
		}
	}
	return 0
}

// resetPeakRSS asks the kernel to forget the high-water mark so the number
// describes the conversion rather than everything that came before it.
func resetPeakRSS() {
	if f, err := os.OpenFile("/proc/self/clear_refs", os.O_WRONLY, 0); err == nil {
		f.WriteString("5\n")
		f.Close()
	}
}

func report(t *testing.T, rs []perfResult) {
	t.Helper()
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Wall < rs[j].Wall })
	var b strings.Builder
	fmt.Fprintf(&b, "\n%-38s %8s %10s %12s %9s %8s\n",
		"configuration", "wall", "pages/s", "peak RSS", "cpu s", "gc")
	for _, r := range rs {
		if r.Err != "" {
			fmt.Fprintf(&b, "%-38s  FAILED: %s\n", r.Config, r.Err)
			continue
		}
		fmt.Fprintf(&b, "%-38s %7.2fs %10.0f %10.1f MB %9.2f %8d\n",
			r.Config, r.Wall, float64(r.Pages)/r.Wall, float64(r.PeakRSS)/1024,
			r.UserCPU+r.SysCPU, r.GCCycles)
	}
	t.Log(b.String())

	if path := os.Getenv("PERF_REPORT"); path != "" {
		data, _ := json.MarshalIndent(rs, "", "  ")
		if err := os.WriteFile(filepath.Join(path), data, 0o644); err != nil {
			t.Logf("could not write the report: %v", err)
		}
	}
}
