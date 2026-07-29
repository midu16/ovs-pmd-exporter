package collector

import (
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openshift/ovs-pmd-exporter/pkg/parser"
	"github.com/openshift/ovs-pmd-exporter/pkg/pmdproc"
	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/klog/v2"
)

type OVSClient interface {
	GetDatapathType() (string, error)
	GetPMDRxqShow() (string, error)
	GetPMDPerfShow() (string, error)
	GetVswitchdPID() (int, error)
}

var (
	assignedQueuesDesc = prometheus.NewDesc(
		"ovs_pmd_assigned_queues",
		"1 if this RX queue is assigned to this PMD thread",
		[]string{"numa_id", "core_id", "port", "queue_id"}, nil,
	)
	rxqUsageDesc = prometheus.NewDesc(
		"ovs_pmd_rxq_usage_ratio",
		"PMD cycle usage percentage per RX queue (0-100)",
		[]string{"numa_id", "core_id", "port", "queue_id"}, nil,
	)
	rxqEnabledDesc = prometheus.NewDesc(
		"ovs_pmd_rxq_enabled",
		"1 if this RX queue is enabled, 0 if disabled",
		[]string{"numa_id", "core_id", "port", "queue_id"}, nil,
	)
	cpuIsolatedDesc = prometheus.NewDesc(
		"ovs_pmd_cpu_isolated",
		"1 if this PMD core is isolated, 0 otherwise",
		[]string{"numa_id", "core_id"}, nil,
	)
	cpuOverheadDesc = prometheus.NewDesc(
		"ovs_pmd_cpu_overhead",
		"PMD overhead percentage per core",
		[]string{"numa_id", "core_id"}, nil,
	)
	upDesc = prometheus.NewDesc(
		"ovs_pmd_up",
		"1 if the exporter successfully scraped OVS, 0 on error",
		nil, nil,
	)
	datapathTypeDesc = prometheus.NewDesc(
		"ovs_pmd_datapath_type",
		"1 for the active OVS datapath type",
		[]string{"type"}, nil,
	)
	scrapeDurationDesc = prometheus.NewDesc(
		"ovs_pmd_scrape_duration_seconds",
		"Time taken for the last OVS scrape",
		nil, nil,
	)
	ctxSwitchesDesc = prometheus.NewDesc(
		"ovs_pmd_context_switches",
		"Voluntary context switches per PMD thread from /proc",
		[]string{"numa_id", "core_id"}, nil,
	)
	nonVolCtxSwitchesDesc = prometheus.NewDesc(
		"ovs_pmd_nonvol_context_switches",
		"Non-voluntary context switches per PMD thread from /proc",
		[]string{"numa_id", "core_id"}, nil,
	)
)

type PMDCollector struct {
	client       OVSClient
	procDir      string
	scrapeErrors prometheus.Counter
	ready        atomic.Bool
	mu           sync.Mutex
}

func New(client OVSClient, procDir string) *PMDCollector {
	return &PMDCollector{
		client:  client,
		procDir: procDir,
		scrapeErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "ovs_pmd_scrape_errors_total",
			Help: "Total number of failed OVS scrapes",
		}),
	}
}

func (c *PMDCollector) IsReady() bool {
	return c.ready.Load()
}

func (c *PMDCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- assignedQueuesDesc
	ch <- rxqUsageDesc
	ch <- rxqEnabledDesc
	ch <- cpuIsolatedDesc
	ch <- cpuOverheadDesc
	ch <- upDesc
	ch <- datapathTypeDesc
	ch <- scrapeDurationDesc
	ch <- ctxSwitchesDesc
	ch <- nonVolCtxSwitchesDesc
	c.scrapeErrors.Describe(ch)
}

func (c *PMDCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()

	start := time.Now()

	dt, err := c.client.GetDatapathType()
	if err != nil {
		klog.Errorf("failed to get datapath type: %v", err)
		ch <- prometheus.MustNewConstMetric(upDesc, prometheus.GaugeValue, 0)
		c.scrapeErrors.Inc()
		c.scrapeErrors.Collect(ch)
		ch <- prometheus.MustNewConstMetric(scrapeDurationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
		return
	}

	c.ready.Store(true)
	ch <- prometheus.MustNewConstMetric(datapathTypeDesc, prometheus.GaugeValue, 1, dt)

	output, err := c.client.GetPMDRxqShow()
	if err != nil {
		klog.Errorf("failed to get pmd-rxq-show: %v", err)
		ch <- prometheus.MustNewConstMetric(upDesc, prometheus.GaugeValue, 0)
		c.scrapeErrors.Inc()
		c.scrapeErrors.Collect(ch)
		ch <- prometheus.MustNewConstMetric(scrapeDurationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
		return
	}

	ch <- prometheus.MustNewConstMetric(upDesc, prometheus.GaugeValue, 1)

	var pmdCoreIDs []int
	if output != "" {
		threads := parser.Parse(output)
		for _, pmd := range threads {
			numaID := strconv.Itoa(pmd.NumaID)
			coreID := strconv.Itoa(pmd.CoreID)
			pmdCoreIDs = append(pmdCoreIDs, pmd.CoreID)

			isolated := 0.0
			if pmd.Isolated {
				isolated = 1.0
			}
			ch <- prometheus.MustNewConstMetric(cpuIsolatedDesc, prometheus.GaugeValue, isolated, numaID, coreID)

			if pmd.OverheadAvail {
				ch <- prometheus.MustNewConstMetric(cpuOverheadDesc, prometheus.GaugeValue, pmd.Overhead, numaID, coreID)
			}

			for _, rxq := range pmd.RxQueues {
				queueID := strconv.Itoa(rxq.QueueID)

				ch <- prometheus.MustNewConstMetric(assignedQueuesDesc, prometheus.GaugeValue, 1, numaID, coreID, rxq.Port, queueID)

				if rxq.UsageAvail {
					ch <- prometheus.MustNewConstMetric(rxqUsageDesc, prometheus.GaugeValue, rxq.Usage, numaID, coreID, rxq.Port, queueID)
				}

				enabled := 0.0
				if rxq.Enabled {
					enabled = 1.0
				}
				ch <- prometheus.MustNewConstMetric(rxqEnabledDesc, prometheus.GaugeValue, enabled, numaID, coreID, rxq.Port, queueID)
			}
		}
	}

	c.collectContextSwitches(ch, pmdCoreIDs)

	c.scrapeErrors.Collect(ch)
	ch <- prometheus.MustNewConstMetric(scrapeDurationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
}

func (c *PMDCollector) collectContextSwitches(ch chan<- prometheus.Metric, pmdCoreIDs []int) {
	if c.procDir == "" {
		return
	}

	pid, err := c.client.GetVswitchdPID()
	if err != nil {
		klog.V(3).Infof("skipping context switch metrics: %v", err)
		return
	}

	stats, err := pmdproc.ReadPMDStats(c.procDir, pid)
	if err != nil {
		klog.V(3).Infof("skipping context switch metrics: %v", err)
		return
	}

	for coreID, stat := range stats {
		coreStr := strconv.FormatUint(coreID, 10)
		numaStr := "0"
		ch <- prometheus.MustNewConstMetric(ctxSwitchesDesc, prometheus.CounterValue, float64(stat.CtxSwitches), numaStr, coreStr)
		ch <- prometheus.MustNewConstMetric(nonVolCtxSwitchesDesc, prometheus.CounterValue, float64(stat.NonVolCtxSwitches), numaStr, coreStr)
	}
}
