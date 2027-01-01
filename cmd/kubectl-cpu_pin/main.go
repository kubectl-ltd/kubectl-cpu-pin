package main

import (
	"flag"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/demo"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/kube"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/render"
)

var Version = "0.2.0"

func main() {
	var (
		kubeconfig        string
		kubecontext       string
		namespace         string
		nodeFilter        string
		outputFormat      string
		throttleThreshold float64
		sampleWindow      time.Duration
		strictMode        bool
		noColor           bool
		runDemo           bool
		showVersion       bool
	)

	fs := flag.NewFlagSet("kubectl-cpu-pin", flag.ExitOnError)
	fs.StringVar(&kubeconfig, "kubeconfig", "", "Path to kubeconfig file (defaults to $KUBECONFIG or ~/.kube/config)")
	fs.StringVar(&kubecontext, "context", "", "Kubernetes context override")
	fs.StringVar(&namespace, "n", "", "Inspect a specific namespace (default: all namespaces)")
	fs.StringVar(&namespace, "namespace", "", "Inspect a specific namespace (default: all namespaces)")
	fs.StringVar(&nodeFilter, "node", "", "Filter audit to a single Kubernetes node name")
	fs.StringVar(&outputFormat, "o", "table", "Output format: table | json | markdown")
	fs.StringVar(&outputFormat, "output", "table", "Output format: table | json | markdown")
	fs.Float64Var(&throttleThreshold, "throttle-threshold", 5.0, "Minimum CFS CPU throttling percentage to flag")
	fs.DurationVar(&sampleWindow, "sample", 0, "Live cAdvisor CFS throttling sample window (e.g. 3s or 5s) for real-time delta instead of cumulative average")
	fs.BoolVar(&strictMode, "strict", false, "Exit with code 1 when CRITICAL CPU pinning or throttling findings exist (CI/preflight mode)")
	fs.BoolVar(&noColor, "no-color", false, "Disable ANSI color output")
	fs.BoolVar(&runDemo, "demo", false, "Run against built-in sample Bare-Metal HFT cluster")
	fs.BoolVar(&showVersion, "version", false, "Print version information")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `kubectl cpu-pin v%s — Inspect Static CPUManager Pinning, NUMA Topology & Live CFS Throttling
Built by KubeCTL Ltd (https://kubectl.ltd)

Usage:
  kubectl cpu-pin [flags]

Flags:
`, Version)
		fs.PrintDefaults()
	}

	_ = fs.Parse(os.Args[1:])
	if showVersion {
		fmt.Printf("kubectl-cpu-pin v%s (https://kubectl.ltd)\n", Version)
		return
	}
	if os.Getenv("NO_COLOR") != "" {
		noColor = true
	}

	var snap analyzer.ClusterSnapshot
	if runDemo {
		snap = demo.Snapshot()
	} else {
		var err error
		snap, err = collectLiveSnapshot(kubeconfig, kubecontext, namespace, nodeFilter, sampleWindow)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error connecting to Kubernetes cluster: %v\nTip: Run 'kubectl cpu-pin --demo' to preview sample output.\n", err)
			os.Exit(1)
		}
	}

	rep := analyzer.Analyze(snap, analyzer.Options{
		Namespace:         namespace,
		NodeFilter:        nodeFilter,
		ThrottleThreshold: throttleThreshold,
	})

	if err := render.Write(os.Stdout, rep, outputFormat, noColor); err != nil {
		fmt.Fprintf(os.Stderr, "Error rendering output: %v\n", err)
		os.Exit(1)
	}

	if strictMode && rep.Summary.CriticalCount > 0 {
		os.Exit(1)
	}
}

func collectLiveSnapshot(kubeconfig, kubecontext, namespace, nodeFilter string, sampleWindow time.Duration) (analyzer.ClusterSnapshot, error) {
	client, err := kube.NewClient(kubeconfig, kubecontext)
	if err != nil {
		return analyzer.ClusterSnapshot{}, err
	}

	snap := analyzer.ClusterSnapshot{
		ContextName: client.ContextName,
		NodeConfigz: map[string]*kube.KubeletConfigz{},
		NodeMetrics: map[string]string{},
	}

	var nodeList kube.NodeList
	if err := client.GetJSON("/api/v1/nodes", &nodeList); err != nil {
		return snap, fmt.Errorf("list nodes: %w", err)
	}
	snap.Nodes = nodeList.Items

	podPath := "/api/v1/pods"
	if namespace != "" {
		podPath = fmt.Sprintf("/api/v1/namespaces/%s/pods", namespace)
	}
	var podList kube.PodList
	if err := client.GetJSON(podPath, &podList); err != nil {
		return snap, fmt.Errorf("list pods: %w", err)
	}
	snap.Pods = podList.Items

	var targetNodes []kube.Node
	for _, n := range snap.Nodes {
		if nodeFilter == "" || n.Metadata.Name == nodeFilter {
			targetNodes = append(targetNodes, n)
		}
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)

	for _, n := range targetNodes {
		nodeName := n.Metadata.Name
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var cfg kube.KubeletConfigz
			if err := client.GetJSON(fmt.Sprintf("/api/v1/nodes/%s/proxy/configz", nodeName), &cfg); err == nil {
				mu.Lock()
				snap.NodeConfigz[nodeName] = &cfg
				mu.Unlock()
			}

			if raw, err := client.GetRaw(fmt.Sprintf("/api/v1/nodes/%s/proxy/metrics/cadvisor", nodeName)); err == nil {
				mu.Lock()
				snap.NodeMetrics[nodeName] = string(raw)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if sampleWindow > 0 && len(targetNodes) > 0 {
		fmt.Fprintf(os.Stderr, "Sampling live Kubelet cAdvisor CFS CPU throttling over %s...\n", sampleWindow)
		time.Sleep(sampleWindow)
		snap.NodeMetricsAfter = map[string]string{}
		snap.SampleWindow = fmt.Sprintf("%s live delta", sampleWindow)

		for _, n := range targetNodes {
			nodeName := n.Metadata.Name
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				if raw, err := client.GetRaw(fmt.Sprintf("/api/v1/nodes/%s/proxy/metrics/cadvisor", nodeName)); err == nil {
					mu.Lock()
					snap.NodeMetricsAfter[nodeName] = string(raw)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	return snap, nil
}
