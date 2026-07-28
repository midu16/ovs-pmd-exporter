# OVS PMD Exporter — Metrics Deep Dive

## Table of Contents

- [Background: Why PMD Metrics Matter](#background-why-pmd-metrics-matter)
- [Data Source: pmd-rxq-show](#data-source-pmd-rxq-show)
- [Exporter Architecture](#exporter-architecture)
- [Metrics Reference](#metrics-reference)
  - [ovs_pmd_assigned_queues](#ovs_pmd_assigned_queues)
  - [ovs_pmd_rxq_usage_ratio](#ovs_pmd_rxq_usage_ratio)
  - [ovs_pmd_rxq_enabled](#ovs_pmd_rxq_enabled)
  - [ovs_pmd_cpu_isolated](#ovs_pmd_cpu_isolated)
  - [ovs_pmd_cpu_overhead](#ovs_pmd_cpu_overhead)
  - [ovs_pmd_up](#ovs_pmd_up)
  - [ovs_pmd_datapath_type](#ovs_pmd_datapath_type)
  - [ovs_pmd_scrape_duration_seconds](#ovs_pmd_scrape_duration_seconds)
  - [ovs_pmd_scrape_errors_total](#ovs_pmd_scrape_errors_total)
- [Label Taxonomy](#label-taxonomy)
- [PromQL Recipes](#promql-recipes)
- [Alerting Recommendations](#alerting-recommendations)
- [Correlation with Other OpenShift Metrics](#correlation-with-other-openshift-metrics)
- [Validation Results](#validation-results)

---

## Background: Why PMD Metrics Matter

In OVS-DPDK environments, **Poll Mode Driver (PMD) threads** are dedicated CPU cores that continuously poll network interface RX queues for incoming packets. Unlike kernel-datapath OVS where the kernel handles packet I/O via interrupts, DPDK bypasses the kernel entirely — PMD threads run in a tight loop consuming 100% CPU on their assigned cores.

### The saturation problem

Each PMD thread handles one or more RX queues from one or more DPDK ports. When the aggregate packet rate on a PMD thread's assigned queues exceeds the thread's processing capacity, **packets are silently dropped at the NIC level** — they never enter the OVS datapath pipeline.

This creates a critical observability gap:

1. **Standard OVS drop counters** (`ovs_vswitchd_interface_rx_dropped_total`) show drops happened but not *where* in the PMD threading model the bottleneck was.
2. **CPU metrics** show 100% utilization on PMD cores — but that's *expected* behavior for DPDK. A PMD core at 100% CPU doesn't mean it's saturated; it means it's polling (which is always the case).
3. **PMD usage** (the fraction of poll cycles spent actually processing packets vs. idle polling) is the real saturation signal — and it's only available from `dpif-netdev/pmd-rxq-show`.

### What saturation looks like

```
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdkphy0          queue-id:  0 (enabled)   pmd usage: 95 %
  port: dpdkvhost0        queue-id:  0 (enabled)   pmd usage:  3 %
  overhead:  1 %
```

A PMD thread with `pmd usage` summing to ~99% across its queues is saturated. The `dpdkphy0` queue is consuming 95% of core 4's cycles. Remediation options:
- **Rebalance**: `ovs-appctl dpif-netdev/pmd-rxq-rebalance` to redistribute queues
- **Add cores**: expand the PMD CPU mask in the PerformanceProfile
- **Isolate**: pin the hot queue to a dedicated core (`isolated: true`)
- **Multi-queue**: add more RX queues to the NIC to spread load

Without this exporter, operators must SSH into nodes and manually run `ovs-appctl` to diagnose saturation — which is neither scalable nor compatible with immutable infrastructure practices.

---

## Data Source: pmd-rxq-show

The exporter scrapes the output of:

```bash
ovs-appctl dpif-netdev/pmd-rxq-show [-secs <N>]
```

This command is **only valid on netdev (userspace/DPDK) datapath**. On kernel datapath (`system@ovs-system`), the command returns an error — the exporter handles this by reporting `ovs_pmd_up 1` with `ovs_pmd_datapath_type{type="system"} 1` and no PMD queue metrics.

### Raw output format (OVS 3.5.2)

```
Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdkphy1          queue-id:  0 (enabled)   pmd usage: 70 %
  port: dpdkvhost0        queue-id:  0 (enabled)   pmd usage:  0 %
  overhead: 11 %
pmd thread numa_id 0 core_id 6:
  isolated : false
  port: dpdkphy0          queue-id:  0 (enabled)   pmd usage: 64 %
  port: dpdkvhost1        queue-id:  0 (enabled)   pmd usage:  0 %
  overhead:  8 %
pmd thread numa_id 1 core_id 3:
  isolated : false
  overhead: NOT AVAIL
```

### Fields parsed

| Field | Location | Type | Notes |
|-------|----------|------|-------|
| `numa_id` | PMD thread header | Integer | NUMA node the PMD core belongs to |
| `core_id` | PMD thread header | Integer | Logical CPU core ID |
| `isolated` | Indented line after header | Boolean | Whether this PMD core is isolated (pinned queues only) |
| `port` | Port/queue line | String | OVS port name (e.g., `dpdkphy0`, `dpdkvhost0`) |
| `queue-id` | Port/queue line | Integer | RX queue index on the port |
| `enabled/disabled` | Port/queue line | Boolean | Whether this queue is actively polled |
| `pmd usage` | Port/queue line | Float (0-100) or `NOT AVAIL` | Percentage of PMD cycles spent processing this queue |
| `overhead` | After all port lines per PMD | Float (0-100) or `NOT AVAIL` | PMD overhead (scheduling, bookkeeping) percentage |

### Parser implementation

The parser (`pkg/parser/parser.go`) uses four compiled regular expressions matched against the OVS source format strings in `lib/dpif-netdev.c`:

```go
pmdThreadRe  = regexp.MustCompile(`^pmd thread numa_id (\d+) core_id (\d+):$`)
isolatedRe   = regexp.MustCompile(`^\s*isolated\s*:\s*(true|false)$`)
rxqUsageRe   = regexp.MustCompile(`^\s*port:\s*(\S+)\s+queue-id:\s*(\d+)\s+\((enabled|disabled)\)\s+pmd usage:\s*([\d.]+)\s*%$`)
overheadRe   = regexp.MustCompile(`^\s*overhead:\s*([\d.]+)\s*%$`)
```

Lines with `NOT AVAIL` are handled by a separate regex (`rxqNoUsageRe`) that captures the queue assignment without a numeric usage value. The parser sets `UsageAvail: false` for these entries, and the collector skips emitting the `ovs_pmd_rxq_usage_ratio` metric for them.

---

## Exporter Architecture

```mermaid
graph TB
    subgraph cluster["OpenShift Cluster"]
        subgraph prom["openshift-monitoring"]
            Prometheus["Prometheus<br/>(platform monitoring)"]
        end

        subgraph ns["openshift-ovs-pmd-exporter namespace"]
            SM["ServiceMonitor<br/>scrape: 30s"]
            PR["PrometheusRule<br/>alerts + recording rules"]

            subgraph ds["DaemonSet (per node)"]
                subgraph exporter["ovs-pmd-exporter container"]
                    subgraph http["HTTP Server :9809"]
                        metrics["/metrics"]
                        healthz["/healthz"]
                        readyz["/readyz"]
                    end

                    subgraph collector["PMDCollector<br/>implements prometheus.Collector"]
                        step1["1. GetDatapathType()<br/>cached 5 min"]
                        step2["2. GetPMDRxqShow()<br/>retry 3x on Connection refused"]
                        step3["3. parser.Parse(output)<br/>regex → []PMDThread"]
                        step4["4. Emit metrics<br/>MustNewConstMetric()"]
                    end
                end

                subgraph hostmounts["Host Mounts (read-only)"]
                    socket["/var/run/openvswitch<br/>db.sock"]
                    bins["/usr/bin<br/>ovs-appctl, ovs-vsctl"]
                    libs["/usr/lib64<br/>shared libraries"]
                end
            end
        end

        subgraph host["Host Node (OVS)"]
            vswitchd["ovs-vswitchd"]
            subgraph dpdk["DPDK Datapath"]
                pmd1["PMD Thread<br/>numa 0 core 4"]
                pmd2["PMD Thread<br/>numa 0 core 6"]
                pmd3["PMD Thread<br/>numa 1 core 10"]
            end
            subgraph nics["Physical NICs"]
                nic1["dpdkphy0<br/>queue 0..N"]
                nic2["dpdkphy1<br/>queue 0..N"]
            end
            subgraph vhosts["vHost Ports"]
                vh1["dpdkvhost0"]
                vh2["dpdkvhost1"]
            end
        end

        GrafanaDash["Grafana Dashboard<br/>ConfigMap"]
    end

    Prometheus -->|"scrape /metrics"| metrics
    SM -.->|"discovers"| metrics
    PR -.->|"evaluated by"| Prometheus
    GrafanaDash -.->|"visualizes"| Prometheus

    metrics -->|"Collect()"| collector
    healthz -->|"200 OK"| healthz
    readyz -->|"200/503"| readyz

    step1 -->|"ovs-vsctl get bridge<br/>br-int datapath_type"| bins
    step2 -->|"ovs-appctl dpif-netdev<br/>pmd-rxq-show"| bins
    step1 --> step2
    step2 --> step3
    step3 --> step4

    bins -->|"Unix socket"| socket
    socket -->|"IPC"| vswitchd

    pmd1 -->|"polls"| nic1
    pmd1 -->|"polls"| vh1
    pmd2 -->|"polls"| nic2
    pmd2 -->|"polls"| vh2
    pmd3 -->|"polls"| nic1

    style cluster fill:#1a1a2e,stroke:#16213e,color:#fff
    style prom fill:#e74c3c22,stroke:#e74c3c,color:#fff
    style ns fill:#2980b922,stroke:#2980b9,color:#fff
    style ds fill:#27ae6022,stroke:#27ae60,color:#fff
    style exporter fill:#8e44ad22,stroke:#8e44ad,color:#fff
    style http fill:#f39c1222,stroke:#f39c12,color:#fff
    style collector fill:#1abc9c22,stroke:#1abc9c,color:#fff
    style hostmounts fill:#95a5a622,stroke:#95a5a6,color:#fff
    style host fill:#e67e2222,stroke:#e67e22,color:#fff
    style dpdk fill:#d3545422,stroke:#d35454,color:#fff
    style nics fill:#3498db22,stroke:#3498db,color:#fff
    style vhosts fill:#9b59b622,stroke:#9b59b6,color:#fff
```

### Metric flow

```mermaid
flowchart LR
    subgraph scrape["Prometheus Scrape"]
        A["GET /metrics"]
    end

    subgraph collect["Collect() method"]
        B{"GetDatapathType()"}
        B -->|"system"| C["Emit:<br/>ovs_pmd_up 1<br/>ovs_pmd_datapath_type system"]
        B -->|"netdev"| D["GetPMDRxqShow()"]
        B -->|"error"| E["Emit:<br/>ovs_pmd_up 0<br/>scrape_errors++"]
        D -->|"success"| F["parser.Parse()"]
        D -->|"error"| G["Emit:<br/>ovs_pmd_up 0<br/>datapath_type netdev<br/>scrape_errors++"]
        F --> H["Per PMD thread:<br/>cpu_isolated<br/>cpu_overhead"]
        F --> I["Per RX queue:<br/>assigned_queues<br/>rxq_usage_ratio<br/>rxq_enabled"]
        H --> J["Emit:<br/>ovs_pmd_up 1<br/>scrape_duration"]
        I --> J
    end

    A --> B

    style scrape fill:#2c3e5022,stroke:#2c3e50,color:#fff
    style collect fill:#16a08522,stroke:#16a085,color:#fff
```

### Deployment topology

```mermaid
graph LR
    subgraph cp["Control Plane Nodes"]
        cp1["master-0<br/>ovs-pmd-exporter pod"]
        cp2["master-1<br/>ovs-pmd-exporter pod"]
        cp3["master-2<br/>ovs-pmd-exporter pod"]
    end

    subgraph workers["Worker Nodes"]
        w1["worker-0<br/>ovs-pmd-exporter pod"]
        w2["worker-1<br/>ovs-pmd-exporter pod"]
    end

    subgraph monitoring["openshift-monitoring"]
        prom["Prometheus"]
        grafana["Grafana / Console"]
    end

    prom -->|":9809/metrics"| cp1
    prom -->|":9809/metrics"| cp2
    prom -->|":9809/metrics"| cp3
    prom -->|":9809/metrics"| w1
    prom -->|":9809/metrics"| w2
    grafana -->|"PromQL"| prom

    style cp fill:#e74c3c22,stroke:#e74c3c,color:#fff
    style workers fill:#3498db22,stroke:#3498db,color:#fff
    style monitoring fill:#2ecc7122,stroke:#2ecc71,color:#fff
```

### Key design decisions

1. **On-demand scraping**: The collector runs OVS commands during each Prometheus scrape (`Collect()` method), not on a timer. This means the metrics are always fresh at scrape time and avoids maintaining a separate goroutine loop.

2. **Datapath type caching**: The datapath type is cached for 5 minutes because it almost never changes at runtime. This avoids an extra `ovs-vsctl` call on every scrape.

3. **Unchecked collector pattern**: The collector uses `prometheus.NewDesc()` descriptors but doesn't implement the checked collector interface. This is intentional — the set of label values varies dynamically based on PMD thread count and queue assignments.

4. **Host binary mounting**: Instead of bundling OVS binaries in the container image (which would require matching the exact OVS version on the host), the DaemonSet mounts `/usr/bin/ovs-appctl` and `/usr/bin/ovs-vsctl` from the host node. This guarantees binary compatibility with the running OVS version.

---

## Metrics Reference

### ovs_pmd_assigned_queues

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `numa_id`, `core_id`, `port`, `queue_id` |
| **Value** | Always `1` when present |
| **When emitted** | For every RX queue line in `pmd-rxq-show` output |

**Role**: This is the primary metric for understanding PMD-to-queue mapping. Each time series represents one assignment: "queue `queue_id` on port `port` is being polled by the PMD thread on core `core_id` (NUMA node `numa_id`)."

**Why it matters**: RX queue assignment is the fundamental unit of PMD workload distribution. When a PMD core is saturated, you need to know *which queues* it's handling to rebalance. This metric enables:

- **Counting queues per PMD**: `count by (numa_id, core_id) (ovs_pmd_assigned_queues)` — if one PMD handles significantly more queues than others, it's a rebalancing candidate.
- **Mapping ports to PMDs**: `ovs_pmd_assigned_queues{port="dpdkphy0"}` shows which PMD cores handle traffic from a specific physical NIC.
- **Detecting assignment changes**: A change in the `assigned_queues` time series indicates an OVS rebalance occurred.

**On kernel datapath**: Not emitted (PMD threads don't exist).

**Example (DPDK environment)**:
```prometheus
ovs_pmd_assigned_queues{core_id="4", numa_id="0", port="dpdkphy0", queue_id="0"} 1
ovs_pmd_assigned_queues{core_id="4", numa_id="0", port="dpdkvhost0", queue_id="0"} 1
ovs_pmd_assigned_queues{core_id="6", numa_id="0", port="dpdkphy1", queue_id="0"} 1
```

---

### ovs_pmd_rxq_usage_ratio

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `numa_id`, `core_id`, `port`, `queue_id` |
| **Value** | 0-100 (percentage of PMD poll cycles) |
| **When emitted** | Only when `pmd usage` is a numeric value (not `NOT AVAIL`) |

**Role**: **This is the most critical metric in the exporter.** It represents the fraction of a PMD thread's poll cycles spent processing packets from a specific RX queue. It is the direct measure of PMD thread saturation.

**Deep dive — what "pmd usage" really measures**:

A PMD thread runs in a continuous polling loop:
```
while (true) {
    for each assigned queue:
        batch = poll_queue(queue)       // check for packets
        if batch:
            process_packets(batch)       // classify, forward, encap/decap
    update_stats()                       // bookkeeping (the "overhead")
}
```

OVS tracks two cycle counters per queue:
- **Processing cycles**: CPU cycles spent in `process_packets()` for that queue
- **Total PMD cycles**: CPU cycles spent in the entire poll loop (all queues + overhead)

`pmd usage = (processing_cycles / total_pmd_cycles) * 100`

Key implications:
- A queue at `0%` means packets arrive but are processed instantly (or no packets arrive)
- A queue at `50%` means half the PMD core's time is spent processing that queue
- The sum of all `pmd usage` values per PMD thread plus `overhead` should approximate `100%` on a busy PMD
- If the sum is well below `100%`, the PMD is idle (spinning without packets to process)

**Saturation thresholds**:
- `< 50%`: Healthy — PMD has headroom
- `50-80%`: Warning — queue is consuming significant PMD capacity
- `> 85%`: Critical — approaching saturation, packet drops imminent
- `> 95%`: Drop zone — packets are being dropped at the NIC ring buffer

**On kernel datapath**: Not emitted.

**Example (DPDK environment)**:
```prometheus
ovs_pmd_rxq_usage_ratio{core_id="4", numa_id="0", port="dpdkphy0", queue_id="0"} 70
ovs_pmd_rxq_usage_ratio{core_id="4", numa_id="0", port="dpdkvhost0", queue_id="0"} 0
ovs_pmd_rxq_usage_ratio{core_id="6", numa_id="0", port="dpdkphy1", queue_id="0"} 64
```

---

### ovs_pmd_rxq_enabled

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `numa_id`, `core_id`, `port`, `queue_id` |
| **Value** | `1` (enabled) or `0` (disabled) |
| **When emitted** | For every RX queue line in `pmd-rxq-show` output |

**Role**: Indicates whether a specific RX queue is actively being polled by its assigned PMD thread.

**Why it matters**: A disabled queue means OVS has intentionally stopped polling it. This can happen during:
- **Rebalancing**: Queues are briefly disabled during `pmd-rxq-rebalance`
- **Port removal**: When an OVS port is being deleted
- **Error conditions**: If the underlying NIC queue encounters a fatal error

A persistently disabled queue is an anomaly — it means packets arriving on that queue are being dropped because nobody is polling them.

**On kernel datapath**: Not emitted.

---

### ovs_pmd_cpu_isolated

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `numa_id`, `core_id` |
| **Value** | `1` (isolated) or `0` (not isolated) |
| **When emitted** | For every PMD thread in `pmd-rxq-show` output |

**Role**: Indicates whether a PMD core is in "isolated" mode. An isolated PMD core has its queues pinned — they will not be moved during automatic rebalancing.

**Deep dive — PMD isolation and PerformanceProfile**:

In CNF workloads on OpenShift, CPU isolation is configured via the Node Tuning Operator (NTO) `PerformanceProfile`:

```yaml
apiVersion: performance.openshift.io/v2
kind: PerformanceProfile
spec:
  cpu:
    reserved: "0-3"        # housekeeping CPUs
    isolated: "4-31"       # workload + PMD CPUs
  userLevelNetworking: true # enables DPDK
```

When `userLevelNetworking: true`, OVS-DPDK allocates PMD threads from the isolated CPU set. The `pmd-cpu-mask` in OVS `other_config` determines which isolated CPUs become PMD threads.

Marking a PMD as `isolated: true` (via `ovs-appctl dpif-netdev/pmd-rxq-assign`) pins specific high-traffic queues to dedicated cores, preventing the automatic rebalancer from moving them. This is essential for latency-sensitive CNF workloads where queue migration would cause brief packet loss.

**Correlation**: Cross-reference `ovs_pmd_cpu_isolated` with `ovs_pmd_rxq_usage_ratio` — an isolated core running at high usage is expected (it's handling a hot queue by design). A non-isolated core at high usage is a candidate for manual isolation or rebalancing.

**On kernel datapath**: Not emitted.

---

### ovs_pmd_cpu_overhead

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `numa_id`, `core_id` |
| **Value** | 0-100 (percentage of PMD poll cycles spent on overhead) |
| **When emitted** | Only when `overhead` is a numeric value (not `NOT AVAIL`) |

**Role**: Measures the percentage of a PMD thread's cycles spent on non-packet-processing work: statistics updates, timer processing, scheduling bookkeeping.

**Why it matters**: High overhead (>15%) indicates the PMD thread is spending too much time on housekeeping relative to packet processing. This can be caused by:
- Too many queues assigned to a single PMD (more queues = more bookkeeping per loop iteration)
- Frequent flow table updates (revalidation)
- OVS internal timer processing

**Normal range**: 2-10% overhead is typical. >15% warrants investigation.

**On kernel datapath**: Not emitted.

---

### ovs_pmd_up

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | None |
| **Value** | `1` (healthy) or `0` (error) |
| **When emitted** | Always, on every scrape |

**Role**: Standard exporter health indicator. Reports whether the exporter successfully communicated with OVS during the current scrape.

**`ovs_pmd_up = 0` causes**:
- OVS vswitchd is not running on the node
- The OVS Unix socket is inaccessible (permissions, socket not mounted)
- `ovs-vsctl` timed out connecting to the OVSDB
- The `ovs-appctl` binary is not available in the container

**On kernel datapath**: Emitted as `1` — the exporter successfully detected the kernel datapath and decided not to scrape PMD metrics (which is correct behavior).

**Validated output (kernel datapath, OCP 4.18.27)**:
```prometheus
ovs_pmd_up 1
```

---

### ovs_pmd_datapath_type

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | `type` |
| **Value** | Always `1` |
| **When emitted** | After successful datapath detection |

**Role**: Informational metric that identifies which OVS datapath type is running on the node. The `type` label is either `system` (kernel datapath) or `netdev` (userspace/DPDK datapath).

**Why it matters**: Enables filtering and dashboard gating. On a mixed cluster where some nodes run DPDK and others don't, this metric lets you:
- Filter Grafana dashboards to show only DPDK nodes
- Set up alerts that only fire on DPDK nodes
- Inventory which nodes have DPDK enabled

**Detection method**: The exporter runs `ovs-vsctl get bridge br-int datapath_type`. An empty or `system` response means kernel datapath; `netdev` means DPDK/userspace.

**Validated output (kernel datapath, OCP 4.18.27)**:
```prometheus
ovs_pmd_datapath_type{type="system"} 1
```

---

### ovs_pmd_scrape_duration_seconds

| Property | Value |
|----------|-------|
| **Type** | Gauge |
| **Labels** | None |
| **Value** | Duration in seconds (float) |
| **When emitted** | Always, on every scrape |

**Role**: Measures how long the OVS scrape took. This includes the time to run `ovs-vsctl` (if datapath type cache expired) and `ovs-appctl pmd-rxq-show`.

**Why it matters**: Scrape duration that significantly exceeds the Prometheus scrape interval (default 30s in our ServiceMonitor) will cause scrape timeouts and gaps in metrics. Typical scrape time is <1ms on a healthy node.

**Elevated scrape duration causes**:
- OVS vswitchd under heavy load (slow to respond to appctl)
- Many PMD threads with many queues (more output to parse)
- OVS Unix socket contention
- Node CPU pressure

**Validated output (kernel datapath, OCP 4.18.27)**:
```prometheus
ovs_pmd_scrape_duration_seconds 9.9048e-05
```

This is ~99 microseconds — well within acceptable range.

---

### ovs_pmd_scrape_errors_total

| Property | Value |
|----------|-------|
| **Type** | Counter |
| **Labels** | None |
| **Value** | Monotonically increasing count |
| **When emitted** | Always, on every scrape |

**Role**: Counts the total number of failed OVS scrapes since the exporter started. A non-zero value indicates the exporter encountered errors communicating with OVS.

**Why it matters**: Unlike `ovs_pmd_up` which shows current state, this counter shows historical reliability. A rising `rate(ovs_pmd_scrape_errors_total[5m])` indicates intermittent OVS communication issues.

**Validated output (kernel datapath, OCP 4.18.27)**:
```prometheus
ovs_pmd_scrape_errors_total 0
```

---

## Label Taxonomy

All PMD queue metrics share a consistent label set:

| Label | Source | Cardinality (typical) | Description |
|-------|--------|----------------------|-------------|
| `numa_id` | `pmd thread numa_id N` | 1-4 per node | NUMA node the PMD core belongs to |
| `core_id` | `pmd thread ... core_id N` | 2-16 per node | Logical CPU core ID |
| `port` | `port: <name>` | 2-20 per node | OVS port name |
| `queue_id` | `queue-id: N` | 1-8 per port | RX queue index |

**Cardinality budget**: For a typical DPDK node with 4 PMD cores, 4 ports, 2 queues per port: `4 * 4 * 2 = 32` time series per queue metric, or `~160` total across all 5 queue-level metrics. This is well within Prometheus's comfortable range even for a large cluster.

**Label relationships**:
- `(numa_id, core_id)` uniquely identifies a PMD thread
- `(port, queue_id)` uniquely identifies an RX queue on a port
- The mapping between PMD threads and RX queues is N:M but at any point, each queue is assigned to exactly one PMD thread

---

## PromQL Recipes

### Total queues per PMD core

```promql
count by (numa_id, core_id, instance) (ovs_pmd_assigned_queues)
```

### PMD cores approaching saturation (sum of queue usage > 80%)

```promql
sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio) > 80
```

### Hottest queue per node

```promql
topk(1, ovs_pmd_rxq_usage_ratio) by (instance)
```

### Queue imbalance ratio (max/min usage across PMDs on same node)

```promql
max by (instance) (
  sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
) /
clamp_min(
  min by (instance) (
    sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
  ), 1
)
```

### Disabled queues (should be 0 in steady state)

```promql
count(ovs_pmd_rxq_enabled == 0) by (instance)
```

### Isolated vs non-isolated core utilization

```promql
# Average usage on isolated cores
avg(
  sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
  * on(numa_id, core_id, instance) group_left()
  ovs_pmd_cpu_isolated == 1
) by (instance)

# Average usage on non-isolated cores
avg(
  sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
  * on(numa_id, core_id, instance) group_left()
  ovs_pmd_cpu_isolated == 0
) by (instance)
```

### Exporter reliability

```promql
# Scrape success rate over last hour
1 - rate(ovs_pmd_scrape_errors_total[1h]) /
    rate(promhttp_metric_handler_requests_total{code="200"}[1h])
```

---

## Alerting Recommendations

### PMD Thread Saturation (Critical)

```yaml
- alert: OVSPMDThreadSaturated
  expr: |
    sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio) > 85
  for: 5m
  labels:
    severity: critical
  annotations:
    summary: "PMD thread on {{ $labels.instance }} core {{ $labels.core_id }} is saturated at {{ $value }}%"
    description: >-
      PMD thread on NUMA {{ $labels.numa_id }} core {{ $labels.core_id }}
      has sustained >85% usage for 5 minutes. Packet drops are imminent.
      Consider running ovs-appctl dpif-netdev/pmd-rxq-rebalance or
      adding more PMD cores via PerformanceProfile pmd-cpu-mask.
    runbook_url: https://github.com/openshift/runbooks/blob/master/alerts/OVSPMDThreadSaturated.md
```

### PMD Queue Imbalance (Warning)

```yaml
- alert: OVSPMDQueueImbalance
  expr: |
    max by (instance) (
      sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
    ) -
    min by (instance) (
      sum by (numa_id, core_id, instance) (ovs_pmd_rxq_usage_ratio)
    ) > 50
  for: 15m
  labels:
    severity: warning
  annotations:
    summary: "PMD queue imbalance detected on {{ $labels.instance }}"
    description: >-
      The usage difference between the busiest and least busy PMD threads
      exceeds 50 percentage points. Run ovs-appctl dpif-netdev/pmd-rxq-rebalance
      to redistribute queues.
```

### PMD Exporter Down

```yaml
- alert: OVSPMDExporterDown
  expr: ovs_pmd_up == 0
  for: 5m
  labels:
    severity: warning
  annotations:
    summary: "OVS PMD exporter cannot reach OVS on {{ $labels.instance }}"
    description: >-
      The ovs-pmd-exporter on {{ $labels.instance }} has been unable to
      communicate with ovs-vswitchd for 5 minutes. Check that OVS is
      running and the db.sock is accessible.
```

### Disabled Queue Detected

```yaml
- alert: OVSPMDQueueDisabled
  expr: ovs_pmd_rxq_enabled == 0
  for: 5m
  labels:
    severity: warning
  annotations:
    summary: "Disabled RX queue on {{ $labels.instance }} port {{ $labels.port }}"
    description: >-
      RX queue {{ $labels.queue_id }} on port {{ $labels.port }} has been
      disabled for 5 minutes. Packets arriving on this queue are being dropped.
```

---

## Correlation with Other OpenShift Metrics

The PMD exporter metrics gain maximum value when correlated with other telemetry sources in the OpenShift monitoring stack:

### Layer 1: Physical NIC drops → PMD saturation

```promql
# Do physical NIC drops correlate with PMD saturation?
# If both spike together, the PMD is the bottleneck.
rate(node_network_receive_drop_total{device=~"ens.*"}[5m])
# correlate with:
sum by (instance) (ovs_pmd_rxq_usage_ratio) > 80
```

### Layer 2: OVS interface drops → Per-queue attribution

```promql
# Standard OVS drops (from ovnkube-node metrics)
rate(ovs_vswitchd_interface_rx_dropped_total[5m])
# Now you can attribute them to specific PMD threads:
ovs_pmd_rxq_usage_ratio{port="dpdkphy0"} > 80
```

### Layer 3: CPU isolation → PMD core mapping

```promql
# Cross-reference with node-exporter CPU metrics
# IRQ load on PMD cores (should be near zero if isolated properly)
rate(node_cpu_seconds_total{mode="irq", cpu=~"4|6|8|10"}[5m])
# PMD cores should show near-zero IRQ time when NTO PerformanceProfile
# correctly isolates them from interrupt processing
```

### Layer 4: OVS netlink overflow → Root cause

```promql
# Netlink overflow (from CNO alerts) tells you packets are being dropped
# in the OVS userspace queue:
increase(ovs_vswitchd_netlink_overflow[5m]) > 0
# PMD saturation is often the root cause:
sum by (instance) (ovs_pmd_rxq_usage_ratio) > 85
```

### Layer 5: NetObserv eBPF drops → PMD context

```promql
# NetObserv's PacketDrop feature tells you WHAT dropped and WHERE:
workload_drop_packets_total{drop_cause=~"OVS_DROP.*"}
# PMD metrics tell you WHY — the PMD thread was saturated:
ovs_pmd_rxq_usage_ratio > 85
```

---

## Validation Results

### Environment

| Component | Version/Detail |
|-----------|---------------|
| OpenShift | 4.18.27 |
| Kubernetes | v1.31.13 |
| OVS | 3.5.2-51.el9fdp |
| Datapath | `system` (kernel) |
| Nodes | 3 control-plane + 2 worker |
| Exporter image | `quay.io/midu/ovs-pmd-exporter:latest` |

### Deployment validation

```
$ oc get ds -n openshift-ovs-pmd-exporter
NAME               DESIRED   CURRENT   READY   UP-TO-DATE   AVAILABLE   NODE SELECTOR
ovs-pmd-exporter   5         5         5       5            5           kubernetes.io/os=linux
```

All 5 pods running on all nodes (3 control-plane + 2 worker).

### Healthz endpoint

```
$ oc exec -n openshift-ovs-pmd-exporter ovs-pmd-exporter-8l687 -- curl -s localhost:9809/healthz
{"status":"ok"}
```

### Readyz endpoint

```
$ oc exec -n openshift-ovs-pmd-exporter ovs-pmd-exporter-8l687 -- curl -s localhost:9809/readyz
{"status":"ready"}
```

### Metrics output (kernel datapath)

```
$ oc exec -n openshift-ovs-pmd-exporter ovs-pmd-exporter-8l687 -- curl -s localhost:9809/metrics | grep ovs_pmd

ovs_pmd_datapath_type{type="system"} 1
ovs_pmd_scrape_duration_seconds 9.9048e-05
ovs_pmd_scrape_errors_total 0
ovs_pmd_up 1
```

**Expected behavior confirmed**: On kernel-datapath nodes:
- `ovs_pmd_up 1` — exporter is healthy and successfully queried OVS
- `ovs_pmd_datapath_type{type="system"} 1` — correctly identified kernel datapath
- No `ovs_pmd_assigned_queues`, `ovs_pmd_rxq_usage_ratio`, `ovs_pmd_rxq_enabled`, `ovs_pmd_cpu_isolated`, or `ovs_pmd_cpu_overhead` metrics — correct, because PMD threads do not exist on kernel datapath
- `ovs_pmd_scrape_errors_total 0` — zero errors
- `ovs_pmd_scrape_duration_seconds ~99µs` — negligible overhead

### Exporter logs

```
I0728 17:37:03.368179  1 main.go:29] starting ovs-pmd-exporter on :9809
I0728 17:37:28.267957  1 client.go:63] OVS datapath type: system
```

Clean startup, correct datapath detection, no errors.

### ServiceMonitor

```
$ oc get servicemonitor -n openshift-ovs-pmd-exporter
NAME               AGE
ovs-pmd-exporter   17m
```

### Service endpoints

```
$ oc get endpoints -n openshift-ovs-pmd-exporter
NAME               ENDPOINTS
ovs-pmd-exporter   172.16.30.20:9809,172.16.30.21:9809,172.16.30.22:9809 + 2 more...
```

All 5 node IPs registered as Prometheus scrape targets.

### Unit tests

```
$ go test -v ./...
=== RUN   TestCollectorMetricNames          --- PASS
=== RUN   TestScrapeErrorCounter            --- PASS
=== RUN   TestDatapathTypeNormalization
    --- PASS: empty_means_kernel
    --- PASS: system_means_kernel
    --- PASS: quoted_system
    --- PASS: netdev
    --- PASS: quoted_netdev
    --- PASS: with_newline
    --- PASS: with_whitespace
=== RUN   TestParse
    --- PASS: empty_output
    --- PASS: kernel_datapath_error
    --- PASS: single_PMD_with_two_ports
    --- PASS: multiple_PMD_threads
    --- PASS: isolated_PMD_thread
    --- PASS: PMD_with_no_assigned_queues
    --- PASS: NOT_AVAIL_usage_values
    --- PASS: disabled_queue
    --- PASS: multiple_queues_per_port
    --- PASS: multi-NUMA

PASS — 19/19 tests passed
```
