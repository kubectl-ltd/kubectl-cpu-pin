package types

type Severity string

const (
	SeverityCritical Severity = "CRITICAL"
	SeverityWarning  Severity = "WARNING"
	SeverityInfo     Severity = "INFO"
)

// NodeCPUSummary holds Kubelet CPUManager, TopologyManager, MemoryManager, and HugePages state.
type NodeCPUSummary struct {
	Name                  string `json:"name"`
	CPUCapacity           string `json:"cpuCapacity"`
	CPUAllocatable        string `json:"cpuAllocatable"`
	CPUManagerPolicy      string `json:"cpuManagerPolicy"`
	FullPCPUsOnly         string `json:"fullPCPUsOnly,omitempty"`
	TopologyManagerPolicy string `json:"topologyManagerPolicy"`
	MemoryManagerPolicy   string `json:"memoryManagerPolicy,omitempty"`
	ReservedSystemCPUs    string `json:"reservedSystemCPUs,omitempty"`
	HugePages1GiCap       string `json:"hugePages1GiCapacity,omitempty"`
	HugePages2MiCap       string `json:"hugePages2MiCapacity,omitempty"`
	PinnedPodCount        int    `json:"pinnedPodCount"`
}

// PinnedWorkload summarizes a Pod's CPU pinning eligibility and QoS alignment.
type PinnedWorkload struct {
	Namespace   string `json:"namespace"`
	Pod         string `json:"pod"`
	Node        string `json:"node"`
	QoSClass    string `json:"qosClass"`
	CPURequest  string `json:"cpuRequest"`
	CPULimit    string `json:"cpuLimit"`
	PinStatus   string `json:"pinStatus"` // PINNED, SHARED_POOL (MISCONFIGURED), NODE_POLICY_NONE
	HugePages1G string `json:"hugePages1Gi,omitempty"`
}

// ThrottleStat holds container CFS CPU throttling telemetry read directly from Kubelet cAdvisor.
type ThrottleStat struct {
	Namespace        string  `json:"namespace"`
	Pod              string  `json:"pod"`
	Container        string  `json:"container"`
	Node             string  `json:"node"`
	PeriodsTotal     float64 `json:"periodsTotal"`
	ThrottledPeriods float64 `json:"throttledPeriods"`
	ThrottledPct     float64 `json:"throttledPercent"`
}

// Finding represents an actionable CPU pinning, NUMA, HugePages, or CFS throttling issue.
type Finding struct {
	Severity       Severity `json:"severity"`
	Code           string   `json:"code"`
	Resource       string   `json:"resource"`
	Message        string   `json:"message"`
	Recommendation string   `json:"recommendation"`
	DocURL         string   `json:"docUrl,omitempty"`
}

// Report aggregates the complete CPU pinning, NUMA, and CFS throttling audit.
type Report struct {
	ClusterContext string           `json:"clusterContext"`
	GeneratedAt    string           `json:"generatedAt"`
	SampleWindow   string           `json:"sampleWindow,omitempty"`
	Nodes          []NodeCPUSummary `json:"nodes"`
	Workloads      []PinnedWorkload `json:"workloads,omitempty"`
	Throttled      []ThrottleStat   `json:"throttledContainers,omitempty"`
	Findings       []Finding        `json:"findings"`
	Summary        ReportSummary    `json:"summary"`
}

type ReportSummary struct {
	TotalNodes        int `json:"totalNodes"`
	StaticCPUNodes    int `json:"staticCPUNodes"`
	SingleNUMANodes   int `json:"singleNumaNodes"`
	PinnedPods        int `json:"pinnedPods"`
	ThrottledContainers int `json:"throttledContainers"`
	CriticalCount     int `json:"criticalCount"`
	WarningCount      int `json:"warningCount"`
	InfoCount         int `json:"infoCount"`
}
