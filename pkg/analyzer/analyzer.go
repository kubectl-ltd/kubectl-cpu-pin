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
	ContextName      string
	Nodes            []kube.Node
	Pods             []kube.Pod
	NodeConfigz      map[string]*kube.KubeletConfigz
	NodeMetrics      map[string]string // raw Prometheus exposition text from /proxy/metrics/cadvisor
	NodeMetricsAfter map[string]string // optional second cAdvisor sample for live delta window
	SampleWindow     string
}

type Options struct {
	Namespace         string
	NodeFilter        string
	ThrottleThreshold float64
}

type ctrKey struct {
	ns, pod, container string
}

var (
	metricRegex = regexp.MustCompile(`^(container_cpu_cfs_(?:throttled_)?periods_total)\{([^}]*)\}\s+([0-9.eE+-]+)`)
	labelRegex  = regexp.MustCompile(`([a-zA-Z0-9_]+)="([^"]*)"`)
)

// Analyze inspects Kubelet CPUManager/TopologyManager policies, HugePages, Pod & native-sidecar
// pinning eligibility, and live/cumulative cAdvisor CFS CPU throttling metrics.
func Analyze(snap ClusterSnapshot, opts Options) types.Report {
	if opts.ThrottleThreshold <= 0 {
		opts.ThrottleThreshold = 5.0
	}

	sampleLabel := snap.SampleWindow
	if sampleLabel == "" && len(snap.NodeMetricsAfter) > 0 {
		sampleLabel = "live delta"
	}

	report := types.Report{
		ClusterContext: snap.ContextName,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		SampleWindow:   sampleLabel,
	}

	hp1GiUsedByNode := map[string]int{}
	for _, pod := range snap.Pods {
		if pod.Spec.NodeName == "" || pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
			continue
		}
		if opts.NodeFilter != "" && pod.Spec.NodeName != opts.NodeFilter {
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
		if opts.NodeFilter != "" && n.Metadata.Name != opts.NodeFilter {
			continue
		}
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

	// Pod-level CPU Pinning eligibility, native sidecar traps & "fake-pinned" linter
	pinnedCountByNode := map[string]int{}
	for _, pod := range snap.Pods {
		if opts.Namespace != "" && pod.Metadata.Namespace != opts.Namespace {
			continue
		}
		if opts.NodeFilter != "" && pod.Spec.NodeName != opts.NodeFilter {
			continue
		}
		if pod.Status.Phase != "Running" && pod.Status.Phase != "Pending" {
			continue
		}

		podRef := fmt.Sprintf("Pod/%s/%s", pod.Metadata.Namespace, pod.Metadata.Name)
		wantsPinning := hasLowLatencyIntent(pod)
		mainContainersInteger := mainContainersAllIntegerCPU(pod)
		badSidecars := findUnpinnedNativeSidecars(pod)
		isGuaranteedInteger := pod.Status.QOSClass == "Guaranteed" && mainContainersInteger && len(badSidecars) == 0
		hasSidecarTrap := pod.Status.QOSClass == "Guaranteed" && mainContainersInteger && len(badSidecars) > 0
		ns, onKnownNode := nodeMap[pod.Spec.NodeName]

		if wantsPinning || isGuaranteedInteger || hasSidecarTrap {
			reqCPU, limCPU, hp1G := summarizePodCPU(pod)
			pinStatus := "PINNED"

			if hasSidecarTrap {
				pinStatus = "SHARED_POOL (SIDECAR_TRAP)"
			} else if !isGuaranteedInteger {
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

		if (wantsPinning || mainContainersInteger) && len(badSidecars) > 0 {
			for _, sc := range badSidecars {
				req := sc.Resources.Requests["cpu"]
				lim := sc.Resources.Limits["cpu"]
				report.Findings = append(report.Findings, types.Finding{
					Severity:       types.SeverityCritical,
					Code:           "CPU_PINNING_SIDECAR_UNPINNED",
					Resource:       podRef + " (initContainer/" + sc.Name + ")",
					Message:        fmt.Sprintf("Native sidecar initContainer (restartPolicy=Always) uses non-integer CPU (%s/%s), preventing Static CPUManager from pinning exclusive cores for this Pod.", emptyVal(req), emptyVal(lim)),
					Recommendation: "Assign identical whole-integer CPU requests == limits to native sidecars, or disable fractional sidecar injection on pinned workloads.",
					DocURL:         DocURLCPU,
				})
			}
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

	// Live Kubelet cAdvisor CFS CPU throttling analysis (real-time delta window or cumulative)
	if len(snap.NodeMetricsAfter) > 0 {
		for nodeName, afterRaw := range snap.NodeMetricsAfter {
			if opts.NodeFilter != "" && nodeName != opts.NodeFilter {
				continue
			}
			beforeRaw := snap.NodeMetrics[nodeName]
			stats := parseCAdvisorDelta(nodeName, beforeRaw, afterRaw, opts.Namespace, opts.ThrottleThreshold)
			report.Throttled = append(report.Throttled, stats...)
		}
	} else {
		for nodeName, rawMetrics := range snap.NodeMetrics {
			if opts.NodeFilter != "" && nodeName != opts.NodeFilter {
				continue
			}
			stats := parseCAdvisorThrottling(nodeName, rawMetrics, opts.Namespace, opts.ThrottleThreshold)
			report.Throttled = append(report.Throttled, stats...)
		}
	}

	sort.Slice(report.Throttled, func(i, j int) bool {
		return report.Throttled[i].ThrottledPct > report.Throttled[j].ThrottledPct
	})
	report.Summary.ThrottledContainers = len(report.Throttled)

	windowNote := ""
	if report.SampleWindow != "" {
		windowNote = fmt.Sprintf(" over %s", report.SampleWindow)
	}
	for _, th := range report.Throttled {
		sev := types.SeverityWarning
		if th.ThrottledPct >= 25.0 {
			sev = types.SeverityCritical
		}
		report.Findings = append(report.Findings, types.Finding{
			Severity:       sev,
			Code:           "CFS_CPU_THROTTLING",
			Resource:       fmt.Sprintf("Pod/%s/%s (%s)", th.Namespace, th.Pod, th.Container),
			Message:        fmt.Sprintf("Container is experiencing %.1f%% CFS CPU throttling%s on node %s (%.0f/%.0f periods throttled).", th.ThrottledPct, windowNote, th.Node, th.ThrottledPeriods, th.PeriodsTotal),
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

func isNativeSidecar(c kube.Container) bool {
	return c.RestartPolicy != nil && strings.EqualFold(*c.RestartPolicy, "Always")
}

func isIntegerEqualCPU(c kube.Container) bool {
	req := c.Resources.Requests["cpu"]
	lim := c.Resources.Limits["cpu"]
	if req == "" || lim == "" || req != lim || strings.HasSuffix(lim, "m") {
		return false
	}
	n, err := strconv.Atoi(lim)
	return err == nil && n > 0
}

func mainContainersAllIntegerCPU(pod kube.Pod) bool {
	if len(pod.Spec.Containers) == 0 {
		return false
	}
	for _, c := range pod.Spec.Containers {
		if !isIntegerEqualCPU(c) {
			return false
		}
	}
	return true
}

func findUnpinnedNativeSidecars(pod kube.Pod) []kube.Container {
	var bad []kube.Container
	for _, ic := range pod.Spec.InitContainers {
		if isNativeSidecar(ic) && !isIntegerEqualCPU(ic) {
			bad = append(bad, ic)
		}
	}
	return bad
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

func extractCAdvisorCounters(raw, nsFilter string) (periods, throttled map[ctrKey]float64) {
	periods = map[ctrKey]float64{}
	throttled = map[ctrKey]float64{}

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
		k := ctrKey{ns: ns, pod: pod, container: ctr}
		if metricName == "container_cpu_cfs_periods_total" {
			periods[k] += val
		} else if metricName == "container_cpu_cfs_throttled_periods_total" {
			throttled[k] += val
		}
	}
	return periods, throttled
}

func parseCAdvisorThrottling(nodeName, raw, nsFilter string, thresholdPct float64) []types.ThrottleStat {
	periods, throttled := extractCAdvisorCounters(raw, nsFilter)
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

func parseCAdvisorDelta(nodeName, beforeRaw, afterRaw, nsFilter string, thresholdPct float64) []types.ThrottleStat {
	pBefore, tBefore := extractCAdvisorCounters(beforeRaw, nsFilter)
	pAfter, tAfter := extractCAdvisorCounters(afterRaw, nsFilter)

	var out []types.ThrottleStat
	for k, totAfter := range pAfter {
		dTot := totAfter - pBefore[k]
		dTh := tAfter[k] - tBefore[k]
		if dTot < 5 || dTh < 0 {
			continue
		}
		pct := (dTh / dTot) * 100.0
		if pct >= thresholdPct {
			out = append(out, types.ThrottleStat{
				Namespace:        k.ns,
				Pod:              k.pod,
				Container:        k.container,
				Node:             nodeName,
				PeriodsTotal:     dTot,
				ThrottledPeriods: dTh,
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

func emptyVal(v string) string {
	if v == "" {
		return "unset"
	}
	return v
}
