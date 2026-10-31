package core

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// Resource policy, from measurement rather than from a target number.
//
// Measured on the owner's 77-page, 40 MB volume at the compact profile — the
// profile that does the most work per page — on an 8-core machine:
//
//	workers   wall      CPU      peak RSS
//	      1   18.3 s   18.7 s     452 MB
//	      2   16.5 s   24.8 s     674 MB
//	      4   14.0 s   30.1 s     757 MB
//	      6   13.8 s   38.8 s     908 MB
//	      8   14.0 s   45.2 s    1327 MB
//
// Four is the knee. Past it the wall time is flat inside measurement noise
// while CPU rises by half and the footprint by three quarters — the work stops
// scaling before the cores run out, so more workers only buy heat and memory.
//
// Garbage-collector headroom is not a speed lever here: GOGC of 50, 100, 200
// and 400 all land within 6% of each other on wall time while the peak ranges
// from 641 MB to 1844 MB. The default is left alone.
//
// What the footprint is actually made of, from the passthrough profile (which
// encodes nothing and still peaks at ~350 MB): the PDF under construction and
// the finished pages waiting to go into it. Parallel encoding adds roughly
// 100 MB per worker in flight on top of that.
const (
	// baseFootprint is what a volume costs before any page is being encoded.
	baseFootprint = 350 << 20
	// perWorkerFootprint is what one page in flight adds: its decoded bitmap,
	// its candidate, and the greyscale copies the quality gate compares.
	perWorkerFootprint = 100 << 20
)

// budgetShare is the fraction of still-available memory a conversion will plan
// around. It leaves the rest for the terminal, the window manager and the file
// cache the conversion itself is reading through.
const budgetShare = 70

// memoryBudget reports how much memory a conversion may plan to use, in bytes,
// or zero when the system will not say. Zero means unconstrained: the policy
// then keeps the throughput-optimal settings, because an unknown amount of
// memory is not a reason to run slowly.
func memoryBudget() int64 {
	avail := availableMemory()
	if avail <= 0 {
		return 0
	}
	return avail * budgetShare / 100
}

// availableMemory asks the operating system how much it can hand out without
// swapping. Only Linux is covered; elsewhere it returns zero and nothing is
// constrained, which is the behaviour this had before the policy existed.
func availableMemory() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		// MemAvailable is the kernel's own estimate of what a new workload
		// can get, reclaimable cache included. MemFree would understate it
		// badly on any machine that has been running a while.
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kb << 10
	}
	return 0
}

// workersForBudget resolves how many pages may be encoded at once.
//
// The cap is the measured knee, not the core count. The budget only ever
// lowers it: on a machine with room to spare the answer is the fast one, and
// on a machine without it the conversion gets slower rather than being killed.
func workersForBudget(cpus int, budget int64) int {
	n := cpus
	if n > maxEncodeWorkers {
		n = maxEncodeWorkers
	}
	if n < 1 {
		n = 1
	}
	if budget <= 0 {
		return n
	}
	affordable := int((budget - baseFootprint) / perWorkerFootprint)
	if affordable < n {
		n = affordable
	}
	// One worker is the floor: a machine too small for the base footprint
	// still gets to try, and the garbage collector is what keeps it alive.
	if n < 1 {
		n = 1
	}
	return n
}

// workerCount resolves the configured parallelism for a volume.
func (o Options) workerCount(pages int) int {
	n := o.Workers
	if n <= 0 {
		n = defaultWorkers()
	}
	if n > pages {
		n = pages
	}
	if n < 1 {
		n = 1
	}
	return n
}

// defaultWorkers is what a front end gets when it does not ask for a number.
func defaultWorkers() int {
	return workersForBudget(runtime.GOMAXPROCS(0), memoryBudget())
}

// MemoryLimit suggests a soft heap limit for the process, in bytes, or zero
// when none should be set.
//
// It is a safety net, not a target. On a machine with memory to spare it lands
// far above the working set and never engages. On a machine without, it makes
// the collector work harder instead of letting the heap grow into the
// out-of-memory killer: measured at a 512 MiB limit, the same conversion ran
// within 1% of its unconstrained time using a third less memory.
//
// A limit the user set themselves always wins; this returns zero then.
func MemoryLimit() int64 {
	if os.Getenv("GOMEMLIMIT") != "" {
		return 0
	}
	return memoryBudget()
}

// Workers reports how many pages would be encoded at once, given the measured
// headroom on this machine. A front end's diagnostics screen shows it: "why is
// this slow" is a question about this number, and the answer depends on the
// machine rather than on the build.
func Workers() int { return defaultWorkers() }

// Headroom is what availableMemory found, or zero where the system does not
// say. The diagnostics screen shows it beside the limit, because a limit
// without the figure it was derived from explains nothing.
func Headroom() int64 { return availableMemory() }
