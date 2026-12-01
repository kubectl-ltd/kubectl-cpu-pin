package analyzer

import (
	"bufio"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/kube"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/types"
)

const DocURLCPU = "https://kubectl.ltd/kubernetes-cpu-pinning-irq-isolation-low-latency.html"

type ClusterSnapshot struct {
	ContextName string
	Nodes       []kube.Node
	Pods        []kube.Pod
	NodeConfigz map[string]*kube.KubeletConfigz
	NodeMetrics map[string]string // raw Prometheus exposition text from /proxy/metrics/cadvisor
}

type Options struct {
	Namespace         string
	ThrottleThreshold float64
}

var (
	metricRegex = regexp.MustCompile(`^(container_cpu_cfs_(?:throttled_)?periods_total)\{([^}]*)\}\s+([0-9.eE+-]+)`)
	labelRegex  = regexp.MustCompile(`([a-zA-Z0-9_]+)="([^"]*)"`)
)

// Analyze inspects Kubelet CPUManager/TopologyManager policies, HugePages, Pod pinning eligibility,
// and live cAdvisor CFS CPU throttling metrics.
func Analyze(snap ClusterSnapshot, opts Options) types.Report {
	if opts.ThrottleThreshold <= 0 {
		opts.ThrottleThreshold = 5.0
	}

	report := types.Report{
		ClusterContext: snap.ContextName,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
	}

	hp1GiUsedByNode := map[string]int{}
	for _, pod := range snap.Pods {
		if pod.Spec.NodeName == "" || pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
			continue
		}
		for _, c := range pod.Spec.Containers {
			if v, ok := c.Resources.Requests["hugepages-1Gi"]; ok && v != "" && v != "0" {
				hp1GiUsedByNode[pod.Spec.NodeName]++
			}
		}
	}

	nodeMap := map[string]types.NodeCPUSummary{}
	for _, n := range snap.Nodes {
		ns := types.NodeCPUSummary{
			Name:                  n.Metadata.Name,
			CPUCapacity:           n.Status.Capacity["cpu"],
			CPUAllocatable:        n.Status.Allocatable["cpu"],
			CPUManagerPolicy:      "unknown",
			TopologyManagerPolicy: "unknown",
			HugePages1GiCap:       nonZero(n.Status.Capacity["hugepages-1Gi"]),
			HugePages2MiCap:       nonZero(n.Status.Capacity["hugepages-2Mi"]),
		}

		if cfg, ok := snap.NodeConfigz[n.Metadata.Name]; ok && cfg != nil {
			kc := cfg.KubeletConfig
			if kc.CPUManagerPolicy != "" {
				ns.CPUManagerPolicy = kc.CPUManagerPolicy
			} else {
				ns.CPUManagerPolicy = "none"
			}
			if kc.TopologyManagerPolicy != "" {
				ns.TopologyManagerPolicy = kc.TopologyManagerPolicy
			} else {
				ns.TopologyManagerPolicy = "none"
			}
			ns.MemoryManagerPolicy = kc.MemoryManagerPolicy
			ns.ReservedSystemCPUs = kc.ReservedSystemCPUs
			if v, ok := kc.CPUManagerPolicyOptions["full-pcpus-only"]; ok {
				ns.FullPCPUsOnly = v
			}
		} else if lbl, ok := n.Metadata.Labels["cpumanager"]; ok && lbl == "true" {
			ns.CPUManagerPolicy = "static"
		}

		if ns.CPUManagerPolicy == "static" {
			report.Summary.StaticCPUNodes++
		}
		if ns.TopologyManagerPolicy == "single-numa-node" {
			report.Summary.SingleNUMANodes++
		}
		nodeMap[ns.Name] = ns
		report.Nodes = append(report.Nodes, ns)
	}
	report.Summary.TotalNodes = len(report.Nodes)

	// Node-level CPUManager, NUMA & HugePages checks
	for _, ns := range report.Nodes {
		if ns.CPUManagerPolicy == "static" && ns.TopologyManagerPolicy == "none" {
			report.Findings = append(report.Findings, types.Finding{
				Severity:       types.SeverityWarning,
				Code:           "CPU_NUMA_UNALIGNED",
				Resource:       "Node/" + ns.Name,
				Message:        "Node enables cpuManagerPolicy=static but topologyManagerPolicy=none (risk of cross-socket NUMA latency).",
				Recommendation: "Set topologyManagerPolicy: single-numa-node and full-pcpus-only: \"true\" in KubeletConfiguration.",
				DocURL:         DocURLCPU,
			})
		}
		if ns.CPUManagerPolicy == "static" && ns.ReservedSystemCPUs == "" {
			report.Findings = append(report.Findings, types.Finding{
				Severity:       types.SeverityWarning,
				Code:           "CPU_HOUSEKEEPING_MISSING",
				Resource:       "Node/" + ns.Name,
				Message:        "Node uses static CPUManager without reservedSystemCPUs; OS/IRQ/Kubelet daemons may contend with pinned cores.",
				Recommendation: "Configure reservedSystemCPUs (e.g. \"0-3\") aligned with kernel isolcpus/irqaffinity.",
				DocURL:         DocURLCPU,
			})
		}
		if ns.HugePages1GiCap != "" && hp1GiUsedByNode[ns.Name] == 0 {
			report.Findings = append(report.Findings, types.Finding{
				Severity:       types.SeverityInfo,
				Code:           "HUGEPAGES_STRANDED",
				Resource:       "Node/" + ns.Name,
				Message:        fmt.Sprintf("Node reserves %s of 1Gi HugePages in RAM, but 0 active pods consume hugepages-1Gi.", ns.HugePages1GiCap),
				Recommendation: "Mount hugepages-1Gi in target low-latency/KubeVirt pods or reclaim unused HugePages boot parameters.",
				DocURL:         DocURLCPU,
			})
		}
	}

	// Pod-level CPU Pinning eligibility & "fake-pinned" linter
	pinnedCountByNode := map[string]int{}
	for _, pod := range snap.Pods {
		if opts.Namespace != "" && pod.Metadata.Namespace != opts.Namespace {
			continue
		}
		if pod.Status.Phase != "Running" && pod.Status.Phase != "Pending" {
			continue
		}

		podRef := fmt.Sprintf("Pod/%s/%s", pod.Metadata.Namespace, pod.Metadata.Name)
		wantsPinning := hasLowLatencyIntent(pod)
		isGuaranteedInteger := pod.Status.QOSClass == "Guaranteed" && allContainersIntegerCPU(pod)
		ns, onKnownNode := nodeMap[pod.Spec.NodeName]

		if wantsPinning || isGuaranteedInteger {
			reqCPU, limCPU, hp1G := summarizePodCPU(pod)
			pinStatus := "PINNED"

			if !isGuaranteedInteger {
				pinStatus = "SHARED_POOL (MISCONFIGURED)"
			} else if onKnownNode && ns.CPUManagerPolicy == "none" {
				pinStatus = "SHARED_POOL (NODE_POLICY_NONE)"
			} else if onKnownNode && ns.CPUManagerPolicy == "static" {
				pinnedCountByNode[ns.Name]++
				report.Summary.PinnedPods++
			}

			report.Workloads = append(report.Workloads, types.PinnedWorkload{
				Namespace:   pod.Metadata.Namespace,
				Pod:         pod.Metadata.Name,
				Node:        pod.Spec.NodeName,
				QoSClass:    pod.Status.QOSClass,
				CPURequest:  reqCPU,
				CPULimit:    limCPU,
				PinStatus:   pinStatus,
				HugePages1G: hp1G,
			})
		}

		if wantsPinning {
			if pod.Status.QOSClass != "Guaranteed" {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityCritical,
					Code:           "CPU_PINNING_NOT_GUARANTEED",
					Resource:       podRef,
					Message:        fmt.Sprintf("Latency-sensitive pod has QoS=%s instead of Guaranteed; Kubelet places it in the shared CFS CPU pool.", pod.Status.QOSClass),
					Recommendation: "Set identical whole-integer CPU and memory requests == limits across every container in the Pod.",
					DocURL:         DocURLCPU,
				})
			}
			for _, c := range pod.Spec.Containers {
				if strings.HasSuffix(c.Resources.Limits["cpu"], "m") {
					report.Findings = append(report.Findings, types.Finding{
						Severity:       types.SeverityCritical,
						Code:           "CPU_PINNING_FRACTIONAL_MILLICORES",
						Resource:       podRef + " (" + c.Name + ")",
						Message:        fmt.Sprintf("Container specifies fractional CPU limit (%s); Static CPUManager only pins whole integer CPUs.", c.Resources.Limits["cpu"]),
						Recommendation: "Set CPU requests and limits to an exact whole integer (e.g. \"2\", \"4\", \"8\").",
						DocURL:         DocURLCPU,
					})
				}
			}
			if onKnownNode && ns.CPUManagerPolicy == "none" {
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityWarning,
					Code:           "CPU_PINNING_NODE_POLICY_NONE",
					Resource:       podRef,
					Message:        fmt.Sprintf("Scheduled on node %s where cpuManagerPolicy=none; exclusive physical cores are NOT pinned.", ns.Name),
					Recommendation: "Enable cpuManagerPolicy: static on target bare-metal node pool and add nodeSelector.",
					DocURL:         DocURLCPU,
				})
			}
		}
	}

	for i := range report.Nodes {
		report.Nodes[i].PinnedPodCount = pinnedCountByNode[report.Nodes[i].Name]
	}

	// Live Kubelet cAdvisor CFS CPU throttling analysis
	for nodeName, rawMetrics := range snap.NodeMetrics {
		stats := parseCAdvisorThrottling(nodeName, rawMetrics, opts.Namespace, opts.ThrottleThreshold)
		report.Throttled = append(report.Throttled, stats...)
	}
	sort.Slice(report.Throttled, func(i, j int) bool {
		return report.Throttled[i].ThrottledPct > report.Throttled[j].ThrottledPct
	})
	report.Summary.ThrottledContainers = len(report.Throttled)

	for _, th := range report.Throttled {
		sev := types.SeverityWarning
		if th.ThrottledPct >= 25.0 {
			sev = types.SeverityCritical
		}
		report.Findings = append(report.Findings, types.Finding{
			Severity:       sev,
			Code:           "CFS_CPU_THROTTLING",
			Resource:       fmt.Sprintf("Pod/%s/%s (%s)", th.Namespace, th.Pod, th.Container),
			Message:        fmt.Sprintf("Container is experiencing %.1f%% CFS CPU throttling on node %s (%.0f/%.0f periods throttled).", th.ThrottledPct, th.Node, th.ThrottledPeriods, th.PeriodsTotal),
			Recommendation: "Raise/remove CFS CPU limits for bursty services, or switch latency-critical pods to Guaranteed whole-integer CPUs.",
			DocURL:         DocURLCPU,
		})
	}

	for _, f := range report.Findings {
		switch f.Severity {
		case types.SeverityCritical:
			report.Summary.CriticalCount++
		case types.SeverityWarning:
			report.Summary.WarningCount++
		case types.SeverityInfo:
			report.Summary.InfoCount++
		}
	}

	return report
}

func hasLowLatencyIntent(pod kube.Pod) bool {
	if pod.Spec.RuntimeClassName != nil {
		rc := strings.ToLower(*pod.Spec.RuntimeClassName)
		if strings.Contains(rc, "perf") || strings.Contains(rc, "latency") || strings.Contains(rc, "rt") {
			return true
		}
	}
	for k := range pod.Metadata.Annotations {
		kl := strings.ToLower(k)
		if strings.Contains(kl, "irq-load-balancing") || strings.Contains(kl, "cpu-load-balancing") || strings.Contains(kl, "cpu-quota") {
			return true
		}
	}
	for _, c := range pod.Spec.Containers {
		for k, v := range c.Resources.Requests {
			if strings.HasPrefix(k, "hugepages-") && v != "0" {
				return true
			}
			if strings.Contains(k, "sriov") {
				return true
			}
		}
	}
	return false
}

func allContainersIntegerCPU(pod kube.Pod) bool {
	if len(pod.Spec.Containers) == 0 {
		return false
	}
	for _, c := range pod.Spec.Containers {
		req := c.Resources.Requests["cpu"]
		lim := c.Resources.Limits["cpu"]
		if req == "" || lim == "" || req != lim || strings.HasSuffix(lim, "m") {
			return false
		}
		n, err := strconv.Atoi(lim)
		if err != nil || n <= 0 {
			return false
		}
	}
	return true
}

func summarizePodCPU(pod kube.Pod) (req, lim, hp1G string) {
	if len(pod.Spec.Containers) == 0 {
		return "-", "-", ""
	}
	c := pod.Spec.Containers[0]
	req = c.Resources.Requests["cpu"]
	lim = c.Resources.Limits["cpu"]
	if req == "" {
		req = "-"
	}
	if lim == "" {
		lim = "-"
	}
	hp1G = nonZero(c.Resources.Requests["hugepages-1Gi"])
	return req, lim, hp1G
}

func parseCAdvisorThrottling(nodeName, raw, nsFilter string, thresholdPct float64) []types.ThrottleStat {
	type key struct{ ns, pod, container string }
	periods := map[key]float64{}
	throttled := map[key]float64{}

	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "container_cpu_cfs_") {
			continue
		}
		m := metricRegex.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		metricName, rawLabels, rawVal := m[1], m[2], m[3]
		val, err := strconv.ParseFloat(rawVal, 64)
		if err != nil {
			continue
		}
		labels := map[string]string{}
		for _, lm := range labelRegex.FindAllStringSubmatch(rawLabels, -1) {
			labels[lm[1]] = lm[2]
		}
		ns, pod, ctr := labels["namespace"], labels["pod"], labels["container"]
		if pod == "" || ctr == "" || ctr == "POD" {
			continue
		}
		if nsFilter != "" && ns != nsFilter {
			continue
		}
		k := key{ns: ns, pod: pod, container: ctr}
		if metricName == "container_cpu_cfs_periods_total" {
			periods[k] += val
		} else if metricName == "container_cpu_cfs_throttled_periods_total" {
			throttled[k] += val
		}
	}

	var out []types.ThrottleStat
	for k, tot := range periods {
		if tot < 20 {
			continue
		}
		th := throttled[k]
		pct := (th / tot) * 100.0
		if pct >= thresholdPct {
			out = append(out, types.ThrottleStat{
				Namespace:        k.ns,
				Pod:              k.pod,
				Container:        k.container,
				Node:             nodeName,
				PeriodsTotal:     tot,
				ThrottledPeriods: th,
				ThrottledPct:     pct,
			})
		}
	}
	return out
}

func nonZero(v string) string {
	if v == "" || v == "0" {
		return ""
	}
	return v
}
