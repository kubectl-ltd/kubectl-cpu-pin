# ⚡ `kubectl cpu-pin`

**Official Kubernetes Krew Plugin to inspect Static `CPUManager` pinning, NUMA `TopologyManager` alignment, native sidecar traps, `1Gi` HugePages, and live Kubelet cAdvisor CFS CPU throttling — without Prometheus.**

Built & maintained by **[KubeCTL Ltd](https://kubectl.ltd)**.

---

## Why `kubectl cpu-pin`?

Configuring low-latency bare-metal Kubernetes or KubeVirt workloads is notoriously error-prone:

1. **Verifies live Kubelet policies (`/proxy/configz`):** Checks `cpuManagerPolicy` (`static` vs `none`), `full-pcpus-only`, `topologyManagerPolicy` (`single-numa-node`), and `reservedSystemCPUs` on every node.
2. **Catches "fake-pinned" Pods & Native Sidecar traps:** Flags latency-sensitive Pods silently pushed into the shared CFS pool due to `Burstable` QoS, fractional millicore CPU limits (`2500m` instead of integer `3`), or Kubernetes 1.29+ native sidecar `initContainers` (`restartPolicy: Always`) using fractional CPU (`500m`).
3. **Real-Time & Cumulative CFS CPU Throttling without Prometheus (`/proxy/metrics/cadvisor`):** Scrapes `container_cpu_cfs_throttled_periods_total` directly from Kubelet — either instantaneously or over a live delta window (`--sample 3s`) to expose active throttling spikes on long-running containers.

---

## Installation

Install via [Krew](https://krew.sigs.k8s.io/) (recommended):

```bash
kubectl krew install cpu-pin
```

Or via Homebrew (macOS & Linux):

```bash
brew install kubectl-ltd/tap/kubectl-cpu-pin
```

---

## Usage

```bash
# Audit current cluster
kubectl cpu-pin

# Measure real-time CFS CPU throttling delta over a 3-second window
kubectl cpu-pin --sample 3s

# Scope audit to a single bare-metal node or namespace
kubectl cpu-pin --node bm-epyc-01 -n trading --throttle-threshold 3.0

# CI / Preflight gate (exits 1 if any CRITICAL findings exist)
kubectl cpu-pin --strict

# Export JSON or Markdown
kubectl cpu-pin -o json
kubectl cpu-pin -o markdown

# Preview built-in Bare-Metal HFT demo
kubectl cpu-pin --demo
```

---

## Reference Blueprint

- **[Kubernetes CPU Pinning, IRQ Isolation & High-Frequency Tuning (2027)](https://kubectl.ltd/kubernetes-cpu-pinning-irq-isolation-low-latency.html)**
- **[kubectl-cpu-pin Documentation](https://kubectl.ltd/kubectl-cpu-pin.html)**
