# Related Jira Issues for ovs-pmd-exporter

This document catalogs Jira issues that share implementation patterns, goals,
or domain overlap with the `ovs-pmd-exporter` project under CNF-24290.

**Generated:** 2026-07-29
**Updated:** 2026-07-29 — Enhanced ovs-pmd-exporter with 3 upstream patterns:
native JSON-RPC, pmd-perf-show metrics, and /proc context switch metrics.

---

## Direct Match: OVS-DPDK Prometheus Exporters

These issues implement the same core concept — a standalone Prometheus exporter
that scrapes OVS-DPDK data and exposes it as metrics.

### OSPRH-9802 — Implement standalone OVS-DPDK prometheus exporter (Closed)

**Highest overlap.** This RHOSO story describes building a standalone OVS-DPDK
telemetry exporter that aggregates DPDK vhostuser statistics with neutron ports
and exposes them via Prometheus. It reads per-port DPDK stats from local ovsdb,
associates them with Nova VM UUIDs and neutron port UUIDs, and exposes them for
scraping. The `ovs-pmd-exporter` differs by focusing specifically on PMD thread
RX queue assignments from `pmd-rxq-show` rather than per-port interface
statistics, but the deployment model (DaemonSet on compute nodes, scraping local
OVS) is identical.

- **Dependencies:** OSPRH-9804 (dataplane service deployment), OSPRH-9805 (Grafana dashboards)
- **Component:** openstack-network-exporter

### OSPRH-13620 — OVS DPDK Metrics collection (Closed)

Parent epic for the RHOSO OVS-DPDK metrics initiative. Covers the full scope:
troubleshooting connectivity/performance in shared virtualized environments,
PMD thread monitoring, flow table statistics, and physical port metrics. Depends
on FDP-847 for JSON command output support. The `ovs-pmd-exporter` addresses a
subset of these requirements (PMD thread RX queue monitoring) in a standalone,
lighter-weight tool for OpenShift CNF environments rather than the full RHOSO
observability stack.

- **Dependencies:** OSPRH-505 (OVS/OVN metrics feature), FDP-847 (JSON output)
- **Components:** openstack-operator

### RHOSSTRAT-557 — Support Prometheus exporter for OVS/OVN metrics [Dataplane nodes] (Closed)

Feature-level tracker for the RHOSO OVS/OVN Prometheus exporter initiative.
Partners with the Fast Data Path team on OVN monitoring approaches. The
`ovs-pmd-exporter` is a complementary tool that fills the OVS-DPDK PMD thread
gap for OpenShift (non-RHOSO) deployments.

---

## Closely Related: PMD Thread Monitoring & Telemetry

These issues address the same underlying problem — visibility into PMD thread
behavior — but through different mechanisms.

### FDP-847 — Add JSON support to OVS commands + PoC with Prometheus (In Progress)

**Upstream prerequisite.** This FDP epic adds JSON output to key OVS commands
including `dpif-netdev/pmd-stats-show`, `dpif-netdev/pmd-sleep-show`,
`upcall/show`, `fdb/stats-show`, and `dpctl/show`, plus a PoC showing this data
exported to Prometheus/Grafana. Once complete, this would provide a native
alternative to the text-parsing approach used by `ovs-pmd-exporter`'s
`parser.go`. The `ovs-pmd-exporter` currently parses `pmd-rxq-show` text output
with regex; FDP-847's JSON support would simplify and harden that path.

- **Upstream tracking:** FDP-2444
- **Components:** ovs-dpdk, openvswitch3.4

### FDP-2444 — Upstream: Add JSON support to OVS commands + PoC with Prometheus (In Progress)

Upstream tracking story for FDP-847. Targets openvswitch 3.4+. When merged,
the `ovs-pmd-exporter` could switch from regex parsing of `pmd-rxq-show` to
structured JSON parsing.

### OSPRH-30295 — Add dpif-netdev/pmd-rxq-show and pmd-sleep-show collection (Backlog)

**Exact data source overlap.** This RHOSO task adds collection and
post-processing of `dpif-netdev/pmd-rxq-show` and `pmd-sleep-show` output to
the `tool-ovs` project. The post-processing extracts per-PMD usage %, RX queue
assignments, and NUMA affinity — the same metrics the `ovs-pmd-exporter`
exposes. This is a batch collection tool (for benchmark runs) rather than a
continuous exporter, but the parsing logic and metric semantics are identical.

- **Parent:** OSPRH-30292

### OSPRH-30292 — Enhance OVS/OVS-DPDK data collection for RHOSO compute nodes (In Progress)

Parent epic for tool-ovs enhancements including PMD RXQ collection, coverage
counter parsing, and DPDK metric collection. Addresses 14 review findings from
a production OVS-DPDK 3.5.2 compute node. The `ovs-pmd-exporter` serves a
similar diagnostic purpose but as a continuous Prometheus endpoint rather than
benchmark-time batch collection.

### RHOSSTRAT-95 — DPDK Telemetry for VNF (New)

Strategic feature for exposing DPDK application CPU and memory usage through
OVS to Prometheus. Addresses the fundamental problem that PMD threads
continuously poll, making traditional CPU accounting impossible. The
`ovs-pmd-exporter` addresses a specific slice of this (per-RXQ usage % from
`pmd-rxq-show`) while this feature targets the broader DPDK telemetry API.

- **Related:** OSPRH-2277 (BZ#2187572)

### OSPRH-2277 — DPDK telemetry for VNFs (Closed)

RHOSO epic tracking the DPDK telemetry initiative. Same scope as RHOSSTRAT-95
but as an implementation tracker. Includes the requirement that VNF CPU/memory
usage be exposed via DPDK telemetry API and then surfaced through a Prometheus
exporter.

---

## Related: OVS-DPDK Performance Issues (exporter would help diagnose)

These issues describe real-world OVS-DPDK performance problems that the
`ovs-pmd-exporter` metrics and alerts would help detect and diagnose.

### OSPRH-32574 — Application latency spikes and packet loss on OVS-DPDK nodes (Critical, Refinement)

A current critical bug where OVS-DPDK compute nodes with 8+ VMs experience
latency spikes and "unreasonably long poll interval" revalidator warnings.
The `OVSPMDThreadSaturated` alert (>85% usage for 5m) and
`OVSPMDQueueImbalance` alert (>50% delta) defined in the `ovs-pmd-exporter`
PrometheusRule would directly surface this type of issue.

### FDP-1580 — ice driver: 40% performance drop without manual PMD pinning (To Do)

Performance degradation when PMD-to-RXQ assignment is automatic rather than
manually pinned. The `ovs-pmd-exporter` metric `ovs_pmd_rxq_usage_ratio`
per-queue would reveal the imbalance that causes this, and the
`OVSPMDQueueImbalance` alert would fire.

### FDP-1143 — Multiple drivers: half performance intermittently with 4-queue 8-PMD configs (To Do)

Intermittent performance degradation in multi-queue, multi-PMD configurations.
The `ovs_pmd_assigned_queues` and `ovs_pmd_rxq_usage_ratio` metrics would
provide continuous visibility into whether queues are balanced across PMDs.

### FDP-1551 — USERSPACE_INVALID_PORT_DROP during PMD packet transmission (To Do)

A race condition in PMD packet transmission during bond rebalancing. While the
`ovs-pmd-exporter` doesn't directly detect this, the `ovs_pmd_up` and
`ovs_pmd_scrape_errors_total` metrics would indicate when OVS is in an
unstable state during rebalancing.

---

## Related: OVS Observability Infrastructure

### RHOSSTRAT-880 — Prometheus exporter for SRIOV metrics [Dataplane nodes] (Closed)

Companion feature to the OVS/OVN exporter (RHOSSTRAT-557), adding SR-IOV
metrics to the same observability stack. The `ovs-pmd-exporter` is OVS-DPDK
only, but in mixed SR-IOV + OVS-DPDK deployments both exporters would run.
References the upstream `openshift/sriov-network-metrics-exporter`.

### OSPRH-25409 — Coverage metrics not emitting zero when absent from ovs coverage/show (Closed)

A bug in the `openstack-network-exporter` where OVS coverage counters only
appear after first increment. The `ovs-pmd-exporter` avoids this pattern by
always emitting `ovs_pmd_assigned_queues` for every discovered queue (the
queue list comes from `pmd-rxq-show` output, so all active queues are always
present).

### OSPRH-15265 — Documentation on OVS/OVN Prometheus exporter deployment (Closed)

Documentation for the RHOSO OVS/OVN exporter. The `ovs-pmd-exporter`'s
deployment model (DaemonSet + ServiceMonitor + PrometheusRule) follows the
same pattern documented here.

### FDP-4163 — Build a must-gather for OVS-DPDK DRA driver content (Refinement)

New initiative for collecting OVS-DPDK diagnostic data via must-gather.
Complementary to the `ovs-pmd-exporter` — must-gather is for post-incident
investigation while the exporter provides continuous monitoring.

### OSPRH-28925 — NFV E2E Performance Analysis MCP Server (New)

An AI-assisted analysis tool with 35 structured tools for querying lab
infrastructure over SSH. Includes OVS-DPDK data analysis capabilities.
Different approach (AI-assisted interactive analysis) vs. the `ovs-pmd-exporter`
(continuous automated metrics), but both aim to simplify OVS-DPDK
troubleshooting.

---

## Summary of Overlap Patterns

| Pattern | ovs-pmd-exporter | Related Issues |
|---------|-----------------|----------------|
| Scrapes `pmd-rxq-show` | Yes (core function) | OSPRH-30295, OSPRH-9802 |
| Prometheus exporter for OVS-DPDK | Yes | OSPRH-9802, OSPRH-13620, RHOSSTRAT-557 |
| Per-PMD thread usage metrics | Yes (`ovs_pmd_rxq_usage_ratio`) | RHOSSTRAT-95, OSPRH-2277, FDP-847 |
| RX queue assignment tracking | Yes (`ovs_pmd_assigned_queues`) | OSPRH-30295, FDP-1580, FDP-1143 |
| DaemonSet deployment on compute nodes | Yes | OSPRH-9804 |
| Grafana dashboards | Yes (ConfigMap) | OSPRH-9805 |
| PrometheusRule alerting | Yes (4 alerts) | No direct equivalent found |
| OVS text output parsing | Yes (regex in `parser.go`) | FDP-847 (aims to replace with JSON) |
| Datapath type detection | Yes (system vs netdev) | OSPRH-9802 |

### Key Differentiators of ovs-pmd-exporter

1. **OpenShift-native** — Targets OCP CNF deployments, not RHOSO
2. **Narrow focus** — Only `pmd-rxq-show` data, not the full OVS/OVN metric surface
3. **Alerting built-in** — Ships PrometheusRule with saturation, imbalance, and availability alerts
4. **Standalone** — No dependency on openstack-operator or EDPM ansible
5. **Lightweight** — 50m CPU / 64Mi memory requests; single binary

### Recommended Actions

- **Coordinate with FDP-847**: When JSON output for OVS commands lands upstream,
  consider switching `parser.go` from regex to JSON parsing
- **Review OSPRH-30295 parsing logic**: Their `pmd_rxq_show_post_process` may
  handle edge cases not yet covered by `ovs-pmd-exporter`'s parser
- **Share alerting rules with OSPRH teams**: The PrometheusRule definitions
  (especially `OVSPMDThreadSaturated` and `OVSPMDQueueImbalance`) appear to be
  novel and could benefit the RHOSO observability stack
- **Link CNF-24290 to OSPRH-30292**: Both address OVS-DPDK PMD observability
  gaps in parallel tracks (OCP vs. RHOSO)
