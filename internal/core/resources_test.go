package core

import "testing"

const mb = 1 << 20

// The measured knee is four workers. More cores do not move it: past four the
// wall time stops improving while CPU and memory keep climbing.
func TestWorkerCountStopsAtTheMeasuredKnee(t *testing.T) {
	for _, cpus := range []int{4, 8, 16, 64} {
		if got := workersForBudget(cpus, 0); got != maxEncodeWorkers {
			t.Errorf("%d cores, no budget known: %d workers, want %d", cpus, got, maxEncodeWorkers)
		}
	}
	if got := workersForBudget(2, 0); got != 2 {
		t.Errorf("2 cores: %d workers, want 2 — the cap is a ceiling, not a target", got)
	}
}

// An unknown amount of memory is not a reason to run slowly. The budget only
// ever lowers the count.
func TestUnknownMemoryDoesNotSlowTheConversionDown(t *testing.T) {
	if got := workersForBudget(8, 0); got != maxEncodeWorkers {
		t.Errorf("%d workers with no memory information, want %d", got, maxEncodeWorkers)
	}
}

// On a machine that cannot hold four pages in flight, the conversion gets
// slower instead of being killed part way through a volume.
func TestTightMemoryReducesParallelismRatherThanFailing(t *testing.T) {
	cases := []struct {
		budget int64
		want   int
	}{
		{8000 * mb, 4}, // a desktop: nothing is constrained
		{1000 * mb, 4}, // 350 base + 4x100 still fits
		{700 * mb, 3},
		{600 * mb, 2},
		{450 * mb, 1},
		{200 * mb, 1}, // below the base footprint: still tries, with one worker
		{1 * mb, 1},
	}
	for _, c := range cases {
		if got := workersForBudget(8, c.budget); got != c.want {
			t.Errorf("budget %d MB: %d workers, want %d", c.budget/mb, got, c.want)
		}
	}
}

// The count never reaches zero, whatever the arithmetic says.
func TestWorkerCountIsNeverZero(t *testing.T) {
	for _, budget := range []int64{-1, 0, 1, baseFootprint} {
		if got := workersForBudget(0, budget); got < 1 {
			t.Errorf("budget %d: %d workers", budget, got)
		}
	}
}

// A limit the user set themselves is theirs to set.
func TestAnExplicitMemoryLimitIsNotOverridden(t *testing.T) {
	t.Setenv("GOMEMLIMIT", "900MiB")
	if got := MemoryLimit(); got != 0 {
		t.Errorf("MemoryLimit() = %d with GOMEMLIMIT set, want 0", got)
	}
}
