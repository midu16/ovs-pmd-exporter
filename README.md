# OVS PMD Exporter

A Prometheus exporter for Open vSwitch (OVS) DPDK Poll Mode Driver (PMD) thread RX queue assignments. Designed for OpenShift 4 clusters running CNF workloads with userspace/DPDK datapath.

## Problem

In DPDK datapath environments, OVS PMD threads poll RX queues for incoming packets. When PMD threads become saturated (high cycle usage), packets are dropped. Standard OVS metrics (`ovs_vswitchd_interface_*_dropped_total`) report aggregate drops but provide no visibility into **which PMD thread or RX queue** is saturated.

This exporter scrapes `ovs-appctl dpif-netdev/pmd-rxq-show` and exposes per-PMD, per-queue metrics that enable operators to:
- Identify saturated PMD cores before packet loss occurs
- Correlate PMD usage with CPU isolation (PerformanceProfile / NTO)
- Monitor RX queue assignment balance across NUMA nodes

## Metrics

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `ovs_pmd_assigned_queues` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | 1 if queue is assigned to this PMD thread |
| `ovs_pmd_rxq_usage_ratio` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | PMD cycle usage % per RX queue (0-100) |
| `ovs_pmd_rxq_enabled` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | 1 if queue is enabled |
| `ovs_pmd_cpu_isolated` | Gauge | `numa_id`, `core_id` | 1 if PMD core is isolated |
| `ovs_pmd_cpu_overhead` | Gauge | `numa_id`, `core_id` | PMD overhead % per core |
| `ovs_pmd_up` | Gauge | — | 1 if scrape succeeded |
| `ovs_pmd_datapath_type` | Gauge | `type` | 1 for active datapath (system/netdev) |
| `ovs_pmd_scrape_duration_seconds` | Gauge | — | Last scrape duration |
| `ovs_pmd_scrape_errors_total` | Counter | — | Total failed scrapes |

## Prerequisites

- OpenShift 4 cluster with OVS (any datapath)
- `podman` for building container images
- `oc` CLI with cluster-admin access

## Build

```bash
# Build container image
make image

# Push to registry
make push
```

## Deploy

```bash
export KUBECONFIG=./kubeconfig

# Deploy all manifests (namespace, RBAC, DaemonSet, ServiceMonitor)
make deploy

# Verify
oc get pods -n openshift-ovs-pmd-exporter
oc get servicemonitor -n openshift-ovs-pmd-exporter
```

## Validate

```bash
# Check healthz
oc exec -n openshift-ovs-pmd-exporter <pod-name> -- curl -s localhost:9809/healthz

# Check metrics
oc exec -n openshift-ovs-pmd-exporter <pod-name> -- curl -s localhost:9809/metrics | grep ovs_pmd
```

## Datapath Behavior

The exporter automatically detects the OVS datapath type:

- **netdev (DPDK):** Scrapes `pmd-rxq-show` and exposes full PMD metrics
- **system (kernel):** Reports `ovs_pmd_up 1` and `ovs_pmd_datapath_type{type="system"} 1` with no PMD queue metrics (PMD threads do not exist on kernel datapath)

## Architecture

```
┌─────────────────────────────────────────────────┐
│  ovs-pmd-exporter DaemonSet (hostNetwork)       │
│                                                 │
│  ┌──────────┐   ┌───────────┐   ┌────────────┐ │
│  │ Collector │──▶│ OVS Client│──▶│ ovs-appctl │ │
│  │ (Prom)   │   │           │   │ Unix socket│ │
│  └────┬─────┘   └───────────┘   └────────────┘ │
│       │                              ▲          │
│       ▼                              │          │
│  ┌──────────┐              /var/run/openvswitch │
│  │ /metrics │              (hostPath volume)    │
│  │ /healthz │                                   │
│  │ /readyz  │                                   │
│  └──────────┘                                   │
└─────────────────────────────────────────────────┘
         │
         ▼
┌─────────────────┐
│ ServiceMonitor  │──▶ Prometheus (platform monitoring)
└─────────────────┘
```

## Security

The exporter requires:
- **hostNetwork**: access to the OVS control socket on the host
- **hostPath volumes**: mount `/var/run/openvswitch` (OVS socket), `/usr/bin` (OVS binaries), `/usr/lib64` (shared libraries)
- **runAsUser: 0**: the OVS Unix socket (`db.sock`) is owned by the openvswitch user (UID 800) with mode `srwxr-x---`, requiring root access
- **privileged SCC**: grants the combination of hostNetwork + hostPath needed

The container itself runs with `readOnlyRootFilesystem: true` and mounts all host paths as read-only.

## Uninstall

```bash
make undeploy
```

## Configuration

| Flag | Default | Description |
|------|---------|-------------|
| `--listen-address` | `:9809` | HTTP listen address |
| `--ovs-rundir` | `/var/run/openvswitch` | OVS runtime directory path |
| `--scrape-interval` | `60` | Seconds window for pmd-rxq-show |
| `--v` | `2` | klog verbosity level |

## License

Apache License 2.0
