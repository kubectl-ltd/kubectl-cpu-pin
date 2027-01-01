package kube

type NodeList struct {
	Items []Node `json:"items"`
}

type Node struct {
	Metadata ObjectMeta `json:"metadata"`
	Status   struct {
		Capacity    map[string]string `json:"capacity"`
		Allocatable map[string]string `json:"allocatable"`
	} `json:"status"`
}

type PodList struct {
	Items []Pod `json:"items"`
}

type Pod struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
	Status   PodStatus  `json:"status"`
}

type ObjectMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type PodSpec struct {
	NodeName         string      `json:"nodeName"`
	RuntimeClassName *string     `json:"runtimeClassName"`
	InitContainers   []Container `json:"initContainers"`
	Containers       []Container `json:"containers"`
}

type Container struct {
	Name          string               `json:"name"`
	RestartPolicy *string              `json:"restartPolicy,omitempty"`
	Resources     ResourceRequirements `json:"resources"`
}

type ResourceRequirements struct {
	Requests map[string]string `json:"requests"`
	Limits   map[string]string `json:"limits"`
}

type PodStatus struct {
	Phase    string `json:"phase"`
	QOSClass string `json:"qosClass"`
}

// KubeletConfigz maps /api/v1/nodes/<node>/proxy/configz
type KubeletConfigz struct {
	KubeletConfig struct {
		CPUManagerPolicy        string            `json:"cpuManagerPolicy"`
		CPUManagerPolicyOptions map[string]string `json:"cpuManagerPolicyOptions"`
		TopologyManagerPolicy   string            `json:"topologyManagerPolicy"`
		TopologyManagerScope    string            `json:"topologyManagerScope"`
		MemoryManagerPolicy     string            `json:"memoryManagerPolicy"`
		ReservedSystemCPUs      string            `json:"reservedSystemCPUs"`
	} `json:"kubeletconfig"`
}
