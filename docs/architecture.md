# OVS PMD Exporter Architecture

## Component Overview

```mermaid
graph LR
    subgraph pkg["Go Packages"]
        appctl["pkg/appctl<br/>JSON-RPC codec + OVS client"]
        ovsclient["pkg/ovsclient<br/>OVS client wrapper"]
        parser["pkg/parser<br/>pmd-rxq-show parser"]
        perfparser["pkg/perfparser<br/>pmd-perf-show parser"]
        collector["pkg/collector<br/>RXQ + context switch collector"]
        perfcollector["pkg/perfcollector<br/>Perf metrics collector"]
        pmdproc["pkg/pmdproc<br/>/proc thread stat reader"]
    end

    ovsclient --> appctl
    collector --> ovsclient
    collector --> parser
    collector --> pmdproc
    perfcollector --> ovsclient
    perfcollector --> perfparser
```

## Data Flow

```mermaid
flowchart TD
    subgraph Sources["Data Sources"]
        S1["ovs-vswitchd<br/>dpif/show"]
        S2["ovs-vswitchd<br/>dpif-netdev/pmd-rxq-show"]
        S3["ovs-vswitchd<br/>dpif-netdev/pmd-perf-show"]
        S4["/proc/PID/task/TID/status"]
    end

    subgraph Transport["Transport"]
        RPC["JSON-RPC over<br/>Unix socket"]
        FS["Filesystem read"]
    end

    subgraph Parsing["Parsing"]
        DP["parseDatapathType()"]
        PP["parser.Parse()"]
        PFP["perfparser.Parse()"]
        PR["pmdproc.ReadPMDStats()"]
    end

    subgraph Metrics["Prometheus Metrics"]
        M1["ovs_pmd_datapath_type<br/>ovs_pmd_up"]
        M2["ovs_pmd_assigned_queues<br/>ovs_pmd_rxq_usage_ratio<br/>ovs_pmd_rxq_enabled<br/>ovs_pmd_cpu_isolated<br/>ovs_pmd_cpu_overhead"]
        M3["ovs_pmd_total_iterations<br/>ovs_pmd_rx/tx_packets<br/>ovs_pmd_lost_upcalls<br/>... (13 metrics)"]
        M4["ovs_pmd_context_switches<br/>ovs_pmd_nonvol_context_switches"]
    end

    S1 -->|JSON-RPC| RPC --> DP --> M1
    S2 -->|JSON-RPC| RPC --> PP --> M2
    S3 -->|JSON-RPC| RPC --> PFP --> M3
    S4 --> FS --> PR --> M4
```

## Deployment Topology

```mermaid
graph TB
    subgraph Cluster["OpenShift Cluster"]
        subgraph Node1["Worker Node 1"]
            DS1["ovs-pmd-exporter<br/>DaemonSet Pod"]
            OVS1["ovs-vswitchd"]
            DS1 -.->|Unix socket| OVS1
        end

        subgraph Node2["Worker Node 2"]
            DS2["ovs-pmd-exporter<br/>DaemonSet Pod"]
            OVS2["ovs-vswitchd"]
            DS2 -.->|Unix socket| OVS2
        end

        subgraph Monitoring["openshift-monitoring"]
            SM["ServiceMonitor"]
            Prom["Prometheus"]
            PR["PrometheusRule<br/>7 alerts<br/>5 recording rules"]
            AM["Alertmanager"]
        end

        DS1 -->|:9809/metrics| SM
        DS2 -->|:9809/metrics| SM
        SM --> Prom
        PR --> Prom
        Prom --> AM
    end
```

## Volume Mounts

| Volume | Host Path | Container Path | Purpose |
|--------|-----------|----------------|---------|
| `ovs-run` | `/var/run/openvswitch` | `/var/run/openvswitch` | OVS Unix socket + PID file |
| `host-proc` | `/proc` | `/host/proc` | PMD thread context switch stats |

The exporter uses native JSON-RPC over the `ovs-vswitchd.<pid>.ctl` Unix socket. No host OVS binaries (`ovs-appctl`, `ovs-vsctl`) or shared libraries (`/usr/lib64`) need to be mounted.

## Collector Pipeline

```mermaid
sequenceDiagram
    participant P as Prometheus
    participant M as /metrics handler
    participant C as PMDCollector
    participant PC as PerfCollector
    participant A as appctl
    participant V as ovs-vswitchd
    participant F as /proc

    P->>M: GET /metrics
    M->>C: Collect()
    C->>A: dpif/show
    A->>V: JSON-RPC
    V->>A: "netdev@ovs-netdev..."
    A->>C: datapath = netdev
    C->>A: dpif-netdev/pmd-rxq-show
    A->>V: JSON-RPC
    V->>A: PMD thread output
    A->>C: raw text
    C->>C: parser.Parse()
    C->>F: ReadPMDStats(procDir, pid)
    F->>C: context switch counts
    C->>M: RXQ + context switch metrics

    M->>PC: Collect()
    PC->>A: dpif-netdev/pmd-perf-show
    A->>V: JSON-RPC
    V->>A: perf stats output
    A->>PC: raw text
    PC->>PC: perfparser.Parse()
    PC->>M: perf metrics

    M->>P: All metrics
```

## Alert Decision Tree

```mermaid
flowchart TD
    Start[PMD Issue Detected] --> Saturated{PMD usage > 85%?}
    Saturated -->|Yes| A1[OVSPMDThreadSaturated<br/>CRITICAL]
    Saturated -->|No| Imbalance{Max-Min > 50%?}

    Imbalance -->|Yes| A2[OVSPMDQueueImbalance<br/>WARNING]
    Imbalance -->|No| LostUpcalls{Lost upcalls > 0?}

    LostUpcalls -->|Yes| A3[OVSPMDLostUpcallsCritical<br/>CRITICAL]
    LostUpcalls -->|No| CtxSwitch{Non-vol ctx switches > 200?}

    CtxSwitch -->|Yes| A4[OVSPMDNonVoluntaryContextSwitchesHigh<br/>CRITICAL]
    CtxSwitch -->|No| Disabled{Queue disabled?}

    Disabled -->|Yes| A5[OVSPMDQueueDisabled<br/>WARNING]
    Disabled -->|No| OK[No Alert]

    A1 --> Fix1[Rebalance queues or<br/>add PMD cores]
    A2 --> Fix2[Run pmd-rxq-rebalance]
    A3 --> Fix3[Investigate flow table<br/>pressure / upcall handler]
    A4 --> Fix4[Check PerformanceProfile<br/>CPU isolation]
    A5 --> Fix5[Check guest VM<br/>queue configuration]
```
