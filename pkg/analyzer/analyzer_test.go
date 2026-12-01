package analyzer_test

import (
	"testing"

	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/demo"
)

func TestDemoCPUPinAndThrottlingAudit(t *testing.T) {
	rep := analyzer.Analyze(demo.Snapshot(), analyzer.Options{ThrottleThreshold: 5.0})

	if rep.Summary.TotalNodes != 2 {
		t.Fatalf("expected 2 nodes, got %d", rep.Summary.TotalNodes)
	}
	if rep.Summary.PinnedPods != 1 {
		t.Fatalf("expected 1 properly pinned pod, got %d", rep.Summary.PinnedPods)
	}
	if rep.Summary.ThrottledContainers != 1 {
		t.Fatalf("expected 1 throttled container, got %d", rep.Summary.ThrottledContainers)
	}

	wantCodes := []string{
		"CPU_NUMA_UNALIGNED",
		"CPU_HOUSEKEEPING_MISSING",
		"HUGEPAGES_STRANDED",
		"CPU_PINNING_NOT_GUARANTEED",
		"CPU_PINNING_FRACTIONAL_MILLICORES",
		"CFS_CPU_THROTTLING",
	}
	got := map[string]bool{}
	for _, f := range rep.Findings {
		got[f.Code] = true
	}
	for _, want := range wantCodes {
		if !got[want] {
			t.Errorf("missing expected finding code %q", want)
		}
	}
}
