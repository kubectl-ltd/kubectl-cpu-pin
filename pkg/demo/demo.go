package demo

import (
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/analyzer"
	"github.com/kubectl-ltd/kubectl-cpu-pin/pkg/kube"
)

func Snapshot() analyzer.ClusterSnapshot {
	perfClass := "performance-low-latency"
	return analyzer.ClusterSnapshot{
		ContextName: "prod-eu-baremetal-hft (DEMO)",
		Nodes: []kube.Node{
			{
				Metadata: kube.ObjectMeta{Name: "bm-epyc-01"},
				Status: struct {
					Capacity    map[string]string `json:"capacity"`
					Allocatable map[string]string `json:"allocatable"`
				}{
					Capacity:    map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
					Allocatable: map[string]string{"cpu": "28", "hugepages-1Gi": "64Gi"},
				},
			},
			{
				Metadata: kube.ObjectMeta{Name: "bm-epyc-02"},
				Status: struct {
					Capacity    map[string]string `json:"capacity"`
					Allocatable map[string]string `json:"allocatable"`
				}{
					Capacity:    map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
					Allocatable: map[string]string{"cpu": "32", "hugepages-1Gi": "64Gi"},
				},
			},
		},
		NodeConfigz: map[string]*kube.KubeletConfigz{
			"bm-epyc-01": {
				KubeletConfig: struct {
					CPUManagerPolicy        string            `json:"cpuManagerPolicy"`
					CPUManagerPolicyOptions map[string]string `json:"cpuManagerPolicyOptions"`
					TopologyManagerPolicy   string            `json:"topologyManagerPolicy"`
					TopologyManagerScope    string            `json:"topologyManagerScope"`
					MemoryManagerPolicy     string            `json:"memoryManagerPolicy"`
					ReservedSystemCPUs      string            `json:"reservedSystemCPUs"`
				}{
					CPUManagerPolicy:        "static",
					CPUManagerPolicyOptions: map[string]string{"full-pcpus-only": "true"},
					TopologyManagerPolicy:   "single-numa-node",
					MemoryManagerPolicy:     "Static",
					ReservedSystemCPUs:      "0-3",
				},
			},
			"bm-epyc-02": {
				KubeletConfig: struct {
					CPUManagerPolicy        string            `json:"cpuManagerPolicy"`
					CPUManagerPolicyOptions map[string]string `json:"cpuManagerPolicyOptions"`
					TopologyManagerPolicy   string            `json:"topologyManagerPolicy"`
					TopologyManagerScope    string            `json:"topologyManagerScope"`
					MemoryManagerPolicy     string            `json:"memoryManagerPolicy"`
					ReservedSystemCPUs      string            `json:"reservedSystemCPUs"`
				}{
					CPUManagerPolicy:      "static",
					TopologyManagerPolicy: "none",
					ReservedSystemCPUs:    "",
				},
			},
		},
		NodeMetrics: map[string]string{
			"bm-epyc-02": `
container_cpu_cfs_periods_total{container="order-router",namespace="trading",pod="fix-gateway-7d8f9"} 1200
container_cpu_cfs_throttled_periods_total{container="order-router",namespace="trading",pod="fix-gateway-7d8f9"} 438
`,
		},
		Pods: []kube.Pod{
			{
				Metadata: kube.ObjectMeta{
					Name:        "matching-engine-pinned",
					Namespace:   "trading",
					Annotations: map[string]string{"irq-load-balancing.crio.io": "disable"},
				},
				Spec: kube.PodSpec{
					NodeName:         "bm-epyc-01",
					RuntimeClassName: &perfClass,
					Containers: []kube.Container{
						{
							Name: "engine",
							Resources: kube.ResourceRequirements{
								Requests: map[string]string{"cpu": "8", "memory": "16Gi", "hugepages-1Gi": "16Gi"},
								Limits:   map[string]string{"cpu": "8", "memory": "16Gi", "hugepages-1Gi": "16Gi"},
							},
						},
					},
				},
				Status: kube.PodStatus{Phase: "Running", QOSClass: "Guaranteed"},
			},
			{
				Metadata: kube.ObjectMeta{
					Name:        "fx-gateway-misconfigured",
					Namespace:   "trading",
					Annotations: map[string]string{"irq-load-balancing.crio.io": "disable"},
				},
				Spec: kube.PodSpec{
					NodeName:         "bm-epyc-01",
					RuntimeClassName: &perfClass,
					Containers: []kube.Container{
						{
							Name: "gateway",
							Resources: kube.ResourceRequirements{
								Requests: map[string]string{"cpu": "2500m", "memory": "4Gi"},
								Limits:   map[string]string{"cpu": "3500m", "memory": "8Gi"},
							},
						},
					},
				},
				Status: kube.PodStatus{Phase: "Running", QOSClass: "Burstable"},
			},
		},
	}
}
