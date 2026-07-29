# OVS PMD Exporter

A Prometheus exporter for Open vSwitch (OVS) DPDK Poll Mode Driver (PMD) thread metrics. Designed for OpenShift 4 clusters running CNF workloads with userspace/DPDK datapath.

## Problem

In DPDK datapath environments, OVS PMD threads poll RX queues for incoming packets. When PMD threads become saturated (high cycle usage), packets are dropped. Standard OVS metrics report aggregate drops but provide no visibility into **which PMD thread or RX queue** is saturated, whether upcalls are being lost, or if the kernel is preempting PMD threads.

This exporter communicates with OVS via native JSON-RPC over Unix sockets (no host binary dependencies) and exposes per-PMD, per-queue metrics from three data sources:

- **`pmd-rxq-show`** — RX queue assignments, usage, isolation, overhead
- **`pmd-perf-show`** — Iterations, packet counts, upcalls, lost upcalls, flow cache hits
- **`/proc`** — Per-PMD-thread voluntary and non-voluntary context switches

## Architecture

```mermaid
graph TB
    subgraph DaemonSet["ovs-pmd-exporter DaemonSet (hostNetwork)"]
        Main[main.go]
        PMDCol[PMD RXQ Collector]
        PerfCol[Perf Collector]
        AppCtl[appctl JSON-RPC]
        ProcReader[/proc Reader]
        Parser[RXQ Parser]
        PerfParser[Perf Parser]

        Main --> PMDCol
        Main --> PerfCol
        PMDCol --> AppCtl
        PMDCol --> Parser
        PMDCol --> ProcReader
        PerfCol --> AppCtl
        PerfCol --> PerfParser
    end

    subgraph Host["Host Node"]
        OVS[ovs-vswitchd]
        Socket[Unix Socket<br/>ovs-vswitchd.pid.ctl]
        Proc["/proc/pid/task/*/status"]
    end

    AppCtl -->|JSON-RPC| Socket
    Socket --> OVS
    ProcReader -->|read| Proc

    subgraph Monitoring["OpenShift Monitoring"]
        SM[ServiceMonitor]
        Prom[Prometheus]
        Rules[PrometheusRule<br/>7 alerts + 5 recording rules]
    end

    Main -->|:9809/metrics| SM
    SM --> Prom
    Rules --> Prom
```

## Metrics

### RXQ Metrics (from `pmd-rxq-show`)

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `ovs_pmd_assigned_queues` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | 1 if queue is assigned to this PMD thread |
| `ovs_pmd_rxq_usage_ratio` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | PMD cycle usage % per RX queue (0-100) |
| `ovs_pmd_rxq_enabled` | Gauge | `numa_id`, `core_id`, `port`, `queue_id` | 1 if queue is enabled |
| `ovs_pmd_cpu_isolated` | Gauge | `numa_id`, `core_id` | 1 if PMD core is isolated |
| `ovs_pmd_cpu_overhead` | Gauge | `numa_id`, `core_id` | PMD overhead % per core |

### Performance Metrics (from `pmd-perf-show`)

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `ovs_pmd_total_iterations` | Counter | `numa_id`, `core_id` | Total PMD loop iterations |
| `ovs_pmd_idle_iterations` | Counter | `numa_id`, `core_id` | Iterations with zero packets received |
| `ovs_pmd_busy_iterations` | Counter | `numa_id`, `core_id` | Iterations spent processing packets |
| `ovs_pmd_sleep_iterations` | Counter | `numa_id`, `core_id` | Iterations spent sleeping |
| `ovs_pmd_sleep_microseconds` | Counter | `numa_id`, `core_id` | Total sleep time in microseconds |
| `ovs_pmd_rx_packets` | Counter | `numa_id`, `core_id` | Packets received |
| `ovs_pmd_tx_packets` | Counter | `numa_id`, `core_id` | Packets transmitted |
| `ovs_pmd_tx_batches` | Gauge | `numa_id`, `core_id` | Transmit batches |
| `ovs_pmd_datapath_passes` | Counter | `numa_id`, `core_id` | Datapath passes |
| `ovs_pmd_total_upcalls` | Counter | `numa_id`, `core_id` | Total upcalls |
| `ovs_pmd_lost_upcalls` | Counter | `numa_id`, `core_id` | Lost upcalls (unrecoverable packet drops) |
| `ovs_pmd_emc_hits` | Counter | `numa_id`, `core_id` | EMC (Exact Match Cache) hits |
| `ovs_pmd_megaflow_hits` | Counter | `numa_id`, `core_id` | Megaflow hits |

### Context Switch Metrics (from `/proc`)

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `ovs_pmd_context_switches` | Counter | `numa_id`, `core_id` | Voluntary context switches per PMD thread |
| `ovs_pmd_nonvol_context_switches` | Counter | `numa_id`, `core_id` | Non-voluntary context switches (kernel preemptions) |

### Exporter Health Metrics

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `ovs_pmd_up` | Gauge | — | 1 if RXQ scrape succeeded |
| `ovs_pmd_datapath_type` | Gauge | `type` | 1 for active datapath (system/netdev) |
| `ovs_pmd_scrape_duration_seconds` | Gauge | — | Last RXQ scrape duration |
| `ovs_pmd_scrape_errors_total` | Counter | — | Total failed RXQ scrapes |
| `ovs_pmd_perf_up` | Gauge | — | 1 if perf scrape succeeded |
| `ovs_pmd_perf_scrape_duration_seconds` | Gauge | — | Last perf scrape duration |
| `ovs_pmd_perf_scrape_errors_total` | Counter | — | Total failed perf scrapes |

## Prerequisites

- OpenShift 4 cluster with OVS (any datapath)
- `podman` for building container images
- `oc` CLI with cluster-admin access

## Build

```bash
make image
make push
```

## Deploy

```bash
export KUBECONFIG=./kubeconfig

make deploy

oc get pods -n openshift-ovs-pmd-exporter
oc get servicemonitor -n openshift-ovs-pmd-exporter
```

## Validate

```bash
oc exec -n openshift-ovs-pmd-exporter <pod-name> -- curl -s localhost:9809/healthz
oc exec -n openshift-ovs-pmd-exporter <pod-name> -- curl -s localhost:9809/metrics | grep ovs_pmd
```

## Datapath Behavior

The exporter automatically detects the OVS datapath type via `dpif/show`:

- **netdev (DPDK):** Full PMD metrics from all three data sources
- **system (kernel):** Reports `ovs_pmd_up 1` and `ovs_pmd_datapath_type{type="system"} 1` with no PMD metrics (PMD threads do not exist on kernel datapath)

## OVS Communication

The exporter communicates with `ovs-vswitchd` via native JSON-RPC over the Unix control socket (`ovs-vswitchd.<pid>.ctl`), eliminating the need to mount host OVS binaries into the container.

```mermaid
sequenceDiagram
    participant E as Exporter
    participant S as Unix Socket
    participant V as ovs-vswitchd

    E->>E: Read PID from ovs-vswitchd.pid
    E->>S: Connect to ovs-vswitchd.PID.ctl
    E->>S: {"method":"dpif/show","params":[],"id":1}
    S->>V: Forward RPC
    V->>S: {"id":1,"result":"netdev@ovs-netdev...","error":null}
    S->>E: Response
    E->>S: {"method":"dpif-netdev/pmd-rxq-show","params":["-secs 60"],"id":2}
    S->>V: Forward RPC
    V->>S: {"id":2,"result":"pmd thread numa_id 0...","error":null}
    S->>E: Response
```

## Alerts

| Alert | Severity | Condition |
|-------|----------|-----------|
| `OVSPMDThreadSaturated` | critical | PMD usage > 85% for 5m |
| `OVSPMDQueueImbalance` | warning | Max-min PMD usage delta > 50% for 15m |
| `OVSPMDExporterDown` | warning | `ovs_pmd_up == 0` for 5m |
| `OVSPMDQueueDisabled` | warning | `ovs_pmd_rxq_enabled == 0` for 5m |
| `OVSPMDScrapeErrors` | warning | Scrape error rate > 0 for 10m |
| `OVSPMDLostUpcallsCritical` | critical | Any lost upcalls in 5m window |
| `OVSPMDNonVoluntaryContextSwitchesHigh` | critical | > 200 non-voluntary context switches in 5m |

## Security

The exporter requires:
- **hostNetwork**: access to the OVS control socket on the host
- **hostPath volumes**: mount `/var/run/openvswitch` (OVS socket + PID file) and `/proc` (read-only, for context switch metrics)
- **runAsUser: 0**: the OVS Unix socket is owned by the openvswitch user with restricted permissions
- **privileged SCC**: grants the combination of hostNetwork + hostPath needed

The container runs with `readOnlyRootFilesystem: true` and mounts all host paths as read-only. No host OVS binaries are mounted — communication is via native JSON-RPC.

## Configuration

| Flag | Default | Description |
|------|---------|-------------|
| `--listen-address` | `:9809` | HTTP listen address |
| `--ovs-rundir` | `/var/run/openvswitch` | OVS runtime directory (socket + PID file) |
| `--scrape-interval` | `60` | Seconds window for pmd-rxq-show |
| `--proc-dir` | `/proc` | Path to procfs (use `/host/proc` in containers) |
| `--v` | `2` | klog verbosity level |

## Uninstall

```bash
make undeploy
```

## License

Apache License 2.0
