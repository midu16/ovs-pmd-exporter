# Cross-Check: ovs-pmd-exporter vs openstack-network-exporter

Deep comparison of the `ovs-pmd-exporter` (CNF-24290) with the upstream
[openstack-network-exporter](https://github.com/openstack-k8s-operators/openstack-network-exporter),
cross-referenced against Jira findings. Goal: identify enhancements, alignment
opportunities, and a path to embed both into OpenShift.

**Generated:** 2026-07-29
**Updated:** 2026-07-29 — P0/P1 items implemented (JSON-RPC, pmd-perf-show, context switches, alerts).

---

## 1. Architecture Comparison

| Aspect | ovs-pmd-exporter | openstack-network-exporter |
|--------|-----------------|---------------------------|
| **Scope** | PMD RXQ only (`pmd-rxq-show`) | 12 collectors: bridge, coverage, datapath, iface, memory, netvf (SR-IOV VF), ovn, ovnnorthd, ovsdbserver, pmd_perf, pmd_rxq, vswitch |
| **OVS communication** | Shells out to `ovs-appctl` / `ovs-vsctl` via `exec.Command` | Native JSON-RPC over Unix socket (`appctl/jsonrpc.go`) + libovsdb for OVSDB |
| **Datapath detection** | `ovs-vsctl get bridge br-int datapath_type` (caches 5 min) | OVSDB query via libovsdb |
| **Deployment** | DaemonSet, hostNetwork, mounts `/var/run/openvswitch`, host binaries (`ovs-appctl`, `ovs-vsctl`), `/usr/lib64` | Podman container (RHOSO EDPM), accesses Unix sockets directly |
| **Config** | CLI flags only | YAML config + env var overrides, selective collectors/metric-sets |
| **TLS** | None | Optional TLS + Basic auth |
| **Health probes** | `/healthz` (liveness), `/readyz` (readiness) | None built-in |
| **Logging** | klog (Kubernetes-native) | syslog-based custom logger |
| **Alerting** | Bundled PrometheusRule (4 alerts + 4 recording rules) | Sample alert YAML files (3 files, not bundled) |
| **Dependencies** | `prometheus/client_golang`, `klog/v2` (2 deps) | `prometheus/client_golang`, `libovsdb`, `rtnetlink`, `goloxi`, `yaml.v3` (5+ deps) |
| **License** | Not specified | Apache-2.0 |

---

## 2. PMD Collector: Line-by-Line Comparison

Both projects parse `dpif-netdev/pmd-rxq-show` output. The regex patterns are
nearly identical.

### 2.1 Shared Regex Patterns

| Pattern | ovs-pmd-exporter (`parser.go`) | openstack-network-exporter (`pmd_rxq/collector.go`) |
|---------|-------------------------------|-----------------------------------------------------|
| PMD thread header | `^pmd thread numa_id (\d+) core_id (\d+):$` | `^pmd thread numa_id (\d+) core_id (\d+):$` |
| Isolated flag | `^\s*isolated\s*:\s*(true\|false)$` | `^\s*isolated\s*:\s*(true\|false)$` |
| RXQ with usage | `^\s*port:\s*(\S+)\s+queue-id:\s*(\d+)\s+\((enabled\|disabled)\)\s+pmd usage:\s*([\d.]+)\s*%$` | `^\s*port:\s*(\S+)\s+queue-id:\s*(\d+)\s+\((enabled\|disabled)\)\s+pmd usage:\s*([\d\.]+)\s*%$` |
| Overhead | `^\s*overhead:\s*([\d.]+)\s*%$` | `^\s*overhead\s*:\s*([\d\.]+)\s*%$` |

**Differences:**
- ovs-pmd-exporter has an extra `rxqNoUsageRe` for `pmd usage: NOT AVAIL` lines
  (the upstream silently ignores these — a gap)
- Label names differ: `numa_id`/`core_id`/`port`/`queue_id` vs `numa`/`cpu`/`interface`/`rxq`

### 2.2 Metrics Comparison

| Metric concept | ovs-pmd-exporter | openstack-network-exporter |
|----------------|-----------------|---------------------------|
| Queue assignment | `ovs_pmd_assigned_queues` (gauge, 1 per queue) | *Not present* |
| RXQ usage % | `ovs_pmd_rxq_usage_ratio` | `ovs_pmd_rxq_usage` |
| RXQ enabled | `ovs_pmd_rxq_enabled` | `ovs_pmd_rxq_enabled` |
| CPU isolated | `ovs_pmd_cpu_isolated` | `ovs_pmd_cpu_isolated` |
| CPU overhead | `ovs_pmd_cpu_overhead` | `ovs_pmd_cpu_overhead` |
| Exporter up | `ovs_pmd_up` | *Not present* (relies on Prometheus `up` metric) |
| Datapath type | `ovs_pmd_datapath_type` | `ovs_dpdk_initialized` (vswitch collector) |
| Scrape duration | `ovs_pmd_scrape_duration_seconds` | *Not present* |
| Scrape errors | `ovs_pmd_scrape_errors_total` | *Not present* |
| Context switches | *Not present* | `ovs_pmd_context_switches`, `ovs_pmd_nonvol_context_switches` |
| PMD perf stats | *Not present* | `ovs_pmd_total_iterations`, `ovs_pmd_idle_iterations`, `ovs_pmd_busy_iterations`, `ovs_pmd_sleep_iterations`, `ovs_pmd_rx_packets`, `ovs_pmd_tx_packets`, `ovs_pmd_total_upcalls`, `ovs_pmd_lost_upcalls`, etc. (13 metrics from `pmd-perf-show`) |

---

## 3. Enhancements for ovs-pmd-exporter (from upstream)

### 3.1 HIGH VALUE — Adopt native JSON-RPC for OVS communication

**Current:** `ovs-pmd-exporter` shells out to `ovs-appctl` and `ovs-vsctl` via
`exec.Command`. This requires mounting host binaries and `/usr/lib64` into the
container (6 volume mounts in the DaemonSet).

**Upstream approach:** `openstack-network-exporter` uses native JSON-RPC over
the Unix control socket (`appctl/jsonrpc.go`). No host binaries needed — just
the socket path.

**Impact:**
- Eliminates 4 volume mounts (`ovs-appctl`, `ovs-vsctl`, `/usr/lib64` x2)
- Removes dependency on host binary versions matching container expectations
- Faster scrapes (no process spawn overhead)
- More reliable (no PATH/library issues)
- Cleaner security posture (no `runAsUser: 0` for binary execution)

**Implementation:** Port the `appctl/jsonrpc.go` module (135 lines) from
openstack-network-exporter. Replace `ovsclient/client.go`'s `exec.Command`
calls with native JSON-RPC calls to the `ovs-vswitchd.PID.ctl` socket.

**Jira link:** Aligns with OSPRH-9804 (dataplane service deployment) which
already solved the socket-sharing problem for the RHOSO exporter.

### 3.2 HIGH VALUE — Add PMD perf-show metrics

**Current gap:** `ovs-pmd-exporter` only scrapes `pmd-rxq-show`. The upstream
`pmd_perf` collector scrapes `dpif-netdev/pmd-perf-show` which provides 13
additional per-PMD metrics including:

- `ovs_pmd_rx_packets` / `ovs_pmd_tx_packets` — packet throughput per PMD
- `ovs_pmd_total_upcalls` / `ovs_pmd_lost_upcalls` — upcall health
- `ovs_pmd_idle_iterations` / `ovs_pmd_busy_iterations` — PMD utilization
- `ovs_pmd_sleep_iterations` / `ovs_pmd_sleep_microseconds` — power mode

**Impact:** Lost upcalls (`ovs_pmd_lost_upcalls`) are the most critical PMD
failure mode — they represent unrecoverable packet drops. The upstream already
has a `OVSPMDLostUpcallsCritical` alert for this. The ovs-pmd-exporter's
`OVSPMDThreadSaturated` alert catches high usage but not the actual drop
signal.

**Jira link:** Directly addresses OSPRH-32574 (latency spikes on OVS-DPDK
nodes) and aligns with FDP-847 (OVS command JSON output + Prometheus PoC).

### 3.3 HIGH VALUE — Add PMD context switch metrics

**Current gap:** The upstream reads `/proc/<vswitchd-pid>/task/*/status` to
extract per-PMD-thread context switch counts. Non-voluntary context switches
indicate the kernel is preempting PMD threads — a critical signal that CPU
isolation (PerformanceProfile) is misconfigured.

**Impact:** The `OVSPMDNonVoluntaryContextSwitchesHigh` alert in the upstream
catches a class of problems invisible to `pmd-rxq-show`: when a PMD core is
being preempted by other processes despite being in the isolated CPU set.

**Implementation:** Port `getVswitchdPmdStat()` from `pmd_rxq/collector.go`
(lines 131-217). Requires mounting `/proc` read-only (already standard for
node exporters on OpenShift).

### 3.4 MEDIUM VALUE — Add metric-set filtering

**Current:** All metrics are always emitted. No way to reduce cardinality.

**Upstream approach:** Metrics are tagged with sets (`base`, `errors`, `perf`,
`counters`, `debug`). Operators configure which sets to enable. This controls
cardinality without code changes.

**Impact:** In large clusters with many PMD threads and queues, metric
cardinality can be high. Set-based filtering lets operators choose
base+errors for production monitoring and enable perf+debug only during
troubleshooting.

### 3.5 MEDIUM VALUE — Configurable collector selection

**Current:** Single monolithic collector, always on.

**Upstream approach:** Each collector can be independently enabled/disabled
via the `collectors` config key.

**Impact:** If the ovs-pmd-exporter grows beyond `pmd-rxq-show` (e.g., adding
`pmd-perf-show`, interface stats), operators should be able to disable
collectors they don't need.

### 3.6 LOW VALUE — NOT AVAIL handling (ovs-pmd-exporter is ahead)

The ovs-pmd-exporter correctly handles `pmd usage: NOT AVAIL` lines via
`rxqNoUsageRe`, setting `UsageAvail: false` and skipping the metric emission.
The upstream openstack-network-exporter silently ignores these lines (they
don't match `rxqUsageRe`), which means queues with NOT AVAIL usage are not
emitted at all — not even with a zero value. The ovs-pmd-exporter's approach
is correct; the upstream should adopt it.

---

## 4. Enhancements for openstack-network-exporter (from ovs-pmd-exporter)

### 4.1 Queue assignment tracking metric

The `ovs_pmd_assigned_queues` gauge (always 1) provides a clean way to
enumerate all PMD-to-queue assignments. The upstream has no equivalent —
operators must infer assignments from the presence of `ovs_pmd_rxq_usage` /
`ovs_pmd_rxq_enabled` time series. Adding this explicit metric enables
simpler PromQL for "how many queues per PMD" queries.

### 4.2 Bundled PrometheusRule with recording rules

The ovs-pmd-exporter ships 4 recording rules:

```
instance:ovs_pmd_rxq_usage_total:sum      — per-PMD aggregate usage
instance:ovs_pmd_assigned_queues:count    — queues per PMD
instance:ovs_pmd_rxq_usage_max:max        — hottest PMD per node
instance:ovs_pmd_rxq_usage_min:min        — coldest PMD per node
```

These enable the `OVSPMDQueueImbalance` alert (max-min > 50% for 15m), which
is a novel and valuable alert not present in the upstream. The upstream's
sample alert files cover lost upcalls and context switches but miss the
imbalance pattern.

### 4.3 OVSPMDQueueDisabled alert

Alert when an RX queue is disabled for 5+ minutes — indicating a guest has
stopped consuming from a queue. Not present in the upstream alerts.

### 4.4 Health probes

The `/healthz` and `/readyz` endpoints in ovs-pmd-exporter are essential for
Kubernetes liveness/readiness probes. The upstream lacks these, relying on
container-level process checks.

### 4.5 NOT AVAIL regex handling

As noted in 3.6, the ovs-pmd-exporter's `rxqNoUsageRe` pattern for
`pmd usage: NOT AVAIL` lines should be contributed upstream.

---

## 5. Label Alignment for OpenShift Convergence

If both exporters run on OpenShift, their PMD metrics must use consistent
labels for dashboards/alerts to work across both.

| Concept | ovs-pmd-exporter | openstack-network-exporter | Recommendation |
|---------|-----------------|---------------------------|----------------|
| NUMA node | `numa_id` | `numa` | `numa_id` (more explicit) |
| CPU core | `core_id` | `cpu` | `core_id` (matches OVS output) |
| Port name | `port` | `interface` | `interface` (standard Prometheus convention) |
| Queue ID | `queue_id` | `rxq` | `queue_id` (more explicit) |

**Recommendation:** Align on a shared label schema before either project
reaches GA in OpenShift. The cost of renaming labels post-GA is high
(dashboard/alert breakage, relabeling configs). Propose a joint PR to agree on
label names.

---

## 6. Path to Embed in OpenShift

### 6.1 Option A: Merge PMD collectors into openstack-network-exporter

**Approach:** Contribute the ovs-pmd-exporter's unique features (assigned
queues metric, NOT AVAIL handling, PrometheusRule with recording rules and
imbalance alert, health probes) to the upstream openstack-network-exporter.
Deploy the upstream exporter as a DaemonSet in OpenShift with only PMD-related
collectors enabled (+ optionally iface, coverage, datapath for full OVS
observability).

**Pros:**
- Single exporter binary for all OVS metrics on both RHOSO and OpenShift
- Inherit upstream's native JSON-RPC communication (no host binary mounts)
- Inherit the 12-collector surface (interface stats, coverage, bridge, etc.)
- Shared maintenance burden with the RHOSO team
- Addresses Jira OSPRH-13620, RHOSSTRAT-557, FDP-847 goals

**Cons:**
- Larger binary/image (more dependencies: libovsdb, rtnetlink, etc.)
- OVN collectors are not relevant for pure OVS-DPDK CNF nodes (but can be
  disabled via config)
- Depends on upstream release cadence

**Implementation steps:**
1. Contribute `rxqNoUsageRe` (NOT AVAIL handling) to upstream `pmd_rxq`
2. Contribute `ovs_pmd_assigned_queues` metric to upstream `pmd_rxq`
3. Contribute PrometheusRule (recording rules + all 4 alerts) to upstream `rules/`
4. Contribute `/healthz` and `/readyz` endpoints to upstream `main.go`
5. Create OpenShift DaemonSet manifests (similar to current ovs-pmd-exporter)
   with `collectors: [pmd-rxq, pmd-perf]` config for minimal PMD-only mode
6. Align label names (one-time breaking change, coordinate with upstream)

### 6.2 Option B: Keep ovs-pmd-exporter standalone, adopt upstream patterns

**Approach:** Keep the ovs-pmd-exporter as a separate project but adopt the
best patterns from the upstream: JSON-RPC communication, pmd-perf-show
metrics, context switch tracking, metric-set filtering.

**Pros:**
- Minimal footprint (single purpose, 2 dependencies)
- Full control over release cadence and features
- No coordination overhead with RHOSO team
- Already has OpenShift-native deployment manifests

**Cons:**
- Duplicated PMD parsing logic between two projects
- Miss the broader OVS metric surface (interface, bridge, coverage, etc.)
- Long-term maintenance of two parallel codebases

**Implementation steps:**
1. Port `appctl/jsonrpc.go` from upstream (drop exec.Command approach)
2. Add `pmd-perf-show` collector (port `pmd_perf/` from upstream)
3. Add context switch metrics (port `getVswitchdPmdStat()` from upstream)
4. Add metric-set config support
5. Add the upstream's PMD alerts (`OVSPMDLostUpcallsCritical`,
   `OVSPMDNonVoluntaryContextSwitchesHigh`)

### 6.3 Option C: Hybrid — ovs-pmd-exporter becomes the OpenShift-native frontend

**Approach:** Use the ovs-pmd-exporter as the lightweight OpenShift entry point
that imports the upstream's collector packages as a Go library.

**Pros:**
- Minimal footprint when only PMD metrics are needed
- Can grow to full OVS observability by enabling more collectors
- OpenShift-native health probes, DaemonSet, ServiceMonitor, PrometheusRule
- Shared parsing/collection code with upstream
- Selective dependency inclusion (only import what you use)

**Cons:**
- Requires upstream to export collector packages as a library (may need API
  stability guarantees)
- Coupling between the two projects' release cycles

**Implementation steps:**
1. Propose upstream API: export `collectors/pmd_rxq`, `collectors/pmd_perf`,
   `appctl` as stable public packages
2. Replace ovs-pmd-exporter's custom parser/collector with upstream imports
3. Keep the OpenShift-specific shell: DaemonSet, ServiceMonitor,
   PrometheusRule, health probes, klog
4. Add config support to select which upstream collectors to enable

---

## 7. Recommended Approach

**Option A (merge upstream)** is the strongest path if the team has bandwidth
to contribute upstream. It aligns with the Jira trajectory:
- OSPRH-9802 already implemented a standalone exporter (Closed)
- RHOSSTRAT-557 established the OVS/OVN exporter as the strategic direction
- FDP-847 is adding JSON output to OVS commands for exactly this use case
- OSPRH-30292 is enhancing PMD data collection in parallel

**Immediate actions regardless of approach:**

| Priority | Action | Effort |
|----------|--------|--------|
| P0 | ~~Port JSON-RPC (`appctl/jsonrpc.go`) to eliminate host binary mounts~~ | **DONE** |
| P0 | ~~Add `pmd-perf-show` collector for lost upcalls / packet counts~~ | **DONE** |
| P1 | ~~Add context switch metrics from `/proc`~~ | **DONE** |
| P1 | Align label names with upstream | 0.5 day (breaking change) |
| P1 | ~~Add upstream's PMD alerts to PrometheusRule~~ | **DONE** |
| P2 | Add metric-set filtering config | 1 day |
| P2 | Contribute NOT AVAIL handling + assigned_queues metric upstream | 0.5 day |
| P2 | Contribute PrometheusRule (recording rules + imbalance alert) upstream | 0.5 day |

---

## 8. Metric Namespace Alignment

For OpenShift convergence, both projects should use the `ovs_pmd_` namespace
for PMD metrics. Current state is already aligned — both use `ovs_pmd_*`.
The only differences are in specific metric names and labels (documented in
sections 2.2 and 5).

If the ovs-pmd-exporter adds interface-level metrics in the future, it should
use the `ovs_interface_*` namespace from the upstream to avoid parallel metric
names for the same underlying data.

---

## 9. Jira Cross-Reference Summary

| Jira | Relevance to alignment |
|------|----------------------|
| **OSPRH-9802** | Closed — the RHOSO standalone exporter. Our ovs-pmd-exporter is the OCP equivalent. |
| **FDP-847** | In Progress — JSON output for OVS commands. When complete, both exporters can switch from text parsing to structured JSON. |
| **OSPRH-30295** | Backlog — adding `pmd-rxq-show` collection to tool-ovs. Same data source, different consumption model (batch vs continuous). |
| **OSPRH-32574** | Critical bug — PMD saturation on multi-VM nodes. Both exporters' `pmd_rxq_usage` metric would catch this; the upstream's `lost_upcalls` metric would catch the resulting drops. |
| **RHOSSTRAT-95** | Strategic — DPDK telemetry for VNF. Long-term direction for CPU/memory telemetry beyond what either exporter currently provides. |
| **FDP-1580** | Performance — 40% drop without manual PMD pinning. The `assigned_queues` metric (unique to ovs-pmd-exporter) directly exposes queue-to-PMD mapping for diagnosing this. |
| **OSPRH-25409** | Bug — coverage metrics not emitting zero. The upstream fixed this in the coverage collector; pattern should be followed for all collectors. |
