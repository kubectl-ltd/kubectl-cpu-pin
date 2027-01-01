package analyzer_test

import (
	"testing"

	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/demo"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/kube"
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

func TestLiveDeltaCAdvisorSampling(t *testing.T) {
	// Container ran for 30 days with 0.2% cumulative throttling, now suddenly throttling 80% over a 3s window
	snap := demo.Snapshot()
	snap.SampleWindow = "3s live delta"
	snap.NodeMetrics = map[string]string{
		"bm-epyc-01": `
container_cpu_cfs_periods_total{container="engine",namespace="trading",pod="matching-engine-pinned"} 100000
container_cpu_cfs_throttled_periods_total{container="engine",namespace="trading",pod="matching-engine-pinned"} 200
`,
	}
	snap.NodeMetricsAfter = map[string]string{
		"bm-epyc-01": `
container_cpu_cfs_periods_total{container="engine",namespace="trading",pod="matching-engine-pinned"} 100050
container_cpu_cfs_throttled_periods_total{container="engine",namespace="trading",pod="matching-engine-pinned"} 240
`,
	}

	rep := analyzer.Analyze(snap, analyzer.Options{ThrottleThreshold: 5.0})
	if rep.Summary.ThrottledContainers != 1 {
		t.Fatalf("expected 1 live-delta throttled container, got %d", rep.Summary.ThrottledContainers)
	}
	th := rep.Throttled[0]
	if th.PeriodsTotal != 50 || th.ThrottledPeriods != 40 {
		t.Fatalf("unexpected delta periods: got %.0f/%.0f, want 40/50", th.ThrottledPeriods, th.PeriodsTotal)
	}
	if th.ThrottledPct < 79.9 || th.ThrottledPct > 80.1 {
		t.Fatalf("expected 80.0%% live throttling, got %.2f%%", th.ThrottledPct)
	}
}

func TestNativeSidecarBreaksStaticCPUPinning(t *testing.T) {
	always := "Always"
	snap := demo.Snapshot()
	snap.Pods = []kube.Pod{
		{
			Metadata: kube.ObjectMeta{Name: "hft-with-istio-sidecar", Namespace: "trading"},
			Spec: kube.PodSpec{
				NodeName: "bm-epyc-01",
				InitContainers: []kube.Container{
					{
						Name:          "istio-proxy",
						RestartPolicy: &always,
						Resources: kube.ResourceRequirements{
							Requests: map[string]string{"cpu": "500m", "memory": "512Mi"},
							Limits:   map[string]string{"cpu": "500m", "memory": "512Mi"},
						},
					},
				},
				Containers: []kube.Container{
					{
						Name: "engine",
						Resources: kube.ResourceRequirements{
							Requests: map[string]string{"cpu": "8", "memory": "16Gi"},
							Limits:   map[string]string{"cpu": "8", "memory": "16Gi"},
						},
					},
				},
			},
			Status: kube.PodStatus{Phase: "Running", QOSClass: "Guaranteed"},
		},
	}

	rep := analyzer.Analyze(snap, analyzer.Options{NodeFilter: "bm-epyc-01"})
	if rep.Summary.TotalNodes != 1 {
		t.Fatalf("expected NodeFilter to restrict report to 1 node, got %d", rep.Summary.TotalNodes)
	}
	if rep.Summary.PinnedPods != 0 {
		t.Fatalf("expected 0 pinned pods due to fractional native sidecar, got %d", rep.Summary.PinnedPods)
	}
	found := false
	for _, f := range rep.Findings {
		if f.Code == "CPU_PINNING_SIDECAR_UNPINNED" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected CPU_PINNING_SIDECAR_UNPINNED finding, got %+v", rep.Findings)
	}
}
