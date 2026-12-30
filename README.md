# ⚡ `kubectl cpu-pin`

**Inspect Kubernetes Static `CPUManager` pinning, NUMA `TopologyManager` alignment, `1Gi` HugePages, and live Kubelet cAdvisor CFS CPU throttling — without Prometheus.**

Built & maintained by **[KubeCTL Ltd](https://kubectl.ltd)**.

---

## Why `kubectl cpu-pin`?

Configuring low-latency bare-metal Kubernetes or KubeVirt workloads is notoriously error-prone:

1. **Verifies live Kubelet policies (`/proxy/configz`):** Checks `cpuManagerPolicy` (`static` vs `none`), `full-pcpus-only`, `topologyManagerPolicy` (`single-numa-node`), and `reservedSystemCPUs` on every node.
2. **Catches "fake-pinned" Pods:** Flags latency-sensitive Pods silently pushed into the shared CFS pool due to `Burstable` QoS or fractional millicore CPU limits (`2500m` instead of integer `3`).
3. **Live CFS CPU Throttling without Prometheus (`/proxy/metrics/cadvisor`):** Scrapes `container_cpu_cfs_throttled_periods_total` directly from Kubelet to surface throttled containers immediately.

---

## Installation

Install via [Krew](https://krew.sigs.k8s.io/):

```bash
kubectl krew install cpu-pin
```

---

## Usage

```bash
# Audit current cluster
kubectl cpu-pin

# Filter by namespace and throttling threshold (%)
kubectl cpu-pin -n trading --throttle-threshold 3.0

# Export JSON or Markdown
kubectl cpu-pin -o json
kubectl cpu-pin -o markdown

# Preview built-in Bare-Metal HFT demo
kubectl cpu-pin --demo
```

---

## Reference Blueprint

- **[Kubernetes CPU Pinning, IRQ Isolation & High-Frequency Tuning (2026)](https://kubectl.ltd/kubernetes-cpu-pinning-irq-isolation-low-latency.html)**
- **[kubectl-cpu-pin Documentation](https://kubectl.ltd/kubectl-cpu-pin.html)**
