package render

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/types"
)

const (
	cReset  = "\033[0m"
	cBold   = "\033[1m"
	cRed    = "\033[31m"
	cYellow = "\033[33m"
	cCyan   = "\033[36m"
	cGreen  = "\033[32m"
	cDim    = "\033[2m"
)

func colorize(noColor bool, code, s string) string {
	if noColor {
		return s
	}
	return code + s + cReset
}

func Write(w io.Writer, rep types.Report, format string, noColor bool) error {
	switch strings.ToLower(format) {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	case "md", "markdown":
		writeMarkdown(w, rep)
		return nil
	default:
		writeTable(w, rep, noColor)
		return nil
	}
}

func writeTable(w io.Writer, rep types.Report, nc bool) {
	fmt.Fprintf(w, "\n%s %s\n",
		colorize(nc, cBold+cCyan, "⚡ kubectl cpu-pin"),
		colorize(nc, cDim, fmt.Sprintf("• Context: %s • by KubeCTL Ltd (https://kubectl.ltd)", rep.ClusterContext)),
	)
	fmt.Fprintln(w, strings.Repeat("─", 96))

	fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "1. NODE CPU MANAGER, NUMA TOPOLOGY & HUGEPAGES"))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NODE\tCPUs\tCPU-MANAGER\tFULL-PCPUs\tTOPOLOGY-MANAGER\tRSVD-CPUs\t1Gi-HP\tPINNED-PODS")
	for _, n := range rep.Nodes {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
			n.Name, n.CPUAllocatable, n.CPUManagerPolicy, emptyDash(n.FullPCPUsOnly),
			n.TopologyManagerPolicy, emptyDash(n.ReservedSystemCPUs), emptyDash(n.HugePages1GiCap), n.PinnedPodCount)
	}
	tw.Flush()

	if len(rep.Workloads) > 0 {
		fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "2. PINNED / LATENCY-SENSITIVE WORKLOADS"))
		twW := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(twW, "NAMESPACE\tPOD\tNODE\tQOS\tCPU REQ/LIM\t1Gi-HP\tPINNING STATUS")
		for _, wl := range rep.Workloads {
			status := wl.PinStatus
			if status == "PINNED" {
				status = colorize(nc, cGreen+cBold, status)
			} else {
				status = colorize(nc, cRed+cBold, status)
			}
			fmt.Fprintf(twW, "%s\t%s\t%s\t%s\t%s/%s\t%s\t%s\n",
				wl.Namespace, wl.Pod, emptyDash(wl.Node), wl.QoSClass, wl.CPURequest, wl.CPULimit, emptyDash(wl.HugePages1G), status)
		}
		twW.Flush()
	}

	if len(rep.Throttled) > 0 {
		hdr := "3. LIVE KUBELET cADVISOR CFS CPU THROTTLING (NO PROMETHEUS REQUIRED)"
		if rep.SampleWindow != "" {
			hdr += fmt.Sprintf(" [%s]", rep.SampleWindow)
		}
		fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, hdr))
		tw2 := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw2, "NAMESPACE\tPOD\tCONTAINER\tNODE\tTHROTTLED %\tPERIODS")
		for _, t := range rep.Throttled {
			pctStr := fmt.Sprintf("%.1f%%", t.ThrottledPct)
			if t.ThrottledPct >= 25.0 {
				pctStr = colorize(nc, cRed+cBold, pctStr)
			} else {
				pctStr = colorize(nc, cYellow, pctStr)
			}
			fmt.Fprintf(tw2, "%s\t%s\t%s\t%s\t%s\t%.0f/%.0f\n",
				t.Namespace, t.Pod, t.Container, t.Node, pctStr, t.ThrottledPeriods, t.PeriodsTotal)
		}
		tw2.Flush()
	}

	fmt.Fprintf(w, "\n%s\n", colorize(nc, cBold, "4. FINDINGS & REMEDIATIONS"))
	if len(rep.Findings) == 0 {
		fmt.Fprintf(w, "  %s Zero CPU pinning, NUMA, or CFS throttling anomalies detected.\n\n", colorize(nc, cGreen+cBold, "✔ PASS"))
		return
	}

	for i, f := range rep.Findings {
		badge := colorize(nc, cCyan, "[INFO]")
		switch f.Severity {
		case types.SeverityCritical:
			badge = colorize(nc, cRed+cBold, "[CRITICAL]")
		case types.SeverityWarning:
			badge = colorize(nc, cYellow+cBold, "[WARNING] ")
		}
		fmt.Fprintf(w, "\n  %d. %s %s — %s\n", i+1, badge, colorize(nc, cBold, f.Code), colorize(nc, cCyan, f.Resource))
		fmt.Fprintf(w, "     • Symptom: %s\n", f.Message)
		fmt.Fprintf(w, "     • Fix:     %s\n", f.Recommendation)
		if f.DocURL != "" {
			fmt.Fprintf(w, "     • Guide:   %s\n", colorize(nc, cDim, f.DocURL))
		}
	}

	fmt.Fprintln(w, "\n"+strings.Repeat("─", 96))
	fmt.Fprintf(w, "Summary: %d Nodes (%d Static-CPU, %d single-numa-node) | %d Pinned Pods | %d Throttled | %s, %s, %s\n\n",
		rep.Summary.TotalNodes,
		rep.Summary.StaticCPUNodes,
		rep.Summary.SingleNUMANodes,
		rep.Summary.PinnedPods,
		rep.Summary.ThrottledContainers,
		colorize(nc, cRed+cBold, fmt.Sprintf("%d Critical", rep.Summary.CriticalCount)),
		colorize(nc, cYellow+cBold, fmt.Sprintf("%d Warning", rep.Summary.WarningCount)),
		colorize(nc, cCyan, fmt.Sprintf("%d Info", rep.Summary.InfoCount)),
	)
}

func writeMarkdown(w io.Writer, rep types.Report) {
	fmt.Fprintf(w, "# kubectl cpu-pin Report (`%s`)\n\n", rep.ClusterContext)
	fmt.Fprintf(w, "- **Nodes:** %d (%d Static CPUManager, %d single-numa-node)\n- **Pinned Pods:** %d\n- **Throttled Containers:** %d\n\n",
		rep.Summary.TotalNodes, rep.Summary.StaticCPUNodes, rep.Summary.SingleNUMANodes, rep.Summary.PinnedPods, rep.Summary.ThrottledContainers)

	fmt.Fprintln(w, "## Node CPU & NUMA Topology")
	fmt.Fprintln(w, "| Node | CPUs | CPUManager | Full PCPUs | TopologyManager | Reserved CPUs | 1Gi HP | Pinned Pods |")
	fmt.Fprintln(w, "| :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: |")
	for _, n := range rep.Nodes {
		fmt.Fprintf(w, "| `%s` | %s | `%s` | `%s` | `%s` | `%s` | %s | %d |\n",
			n.Name, n.CPUAllocatable, n.CPUManagerPolicy, emptyDash(n.FullPCPUsOnly),
			n.TopologyManagerPolicy, emptyDash(n.ReservedSystemCPUs), emptyDash(n.HugePages1GiCap), n.PinnedPodCount)
	}

	fmt.Fprintln(w, "\n## Findings")
	for _, f := range rep.Findings {
		fmt.Fprintf(w, "- **[%s] `%s`** (`%s`): %s  \n  *Fix:* %s\n",
			f.Severity, f.Code, f.Resource, f.Message, f.Recommendation)
	}
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
