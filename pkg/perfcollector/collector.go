package perfcollector

import (
	"strconv"
	"sync"
	"time"

	"github.com/openshift/ovs-pmd-exporter/pkg/perfparser"
	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/klog/v2"
)

type OVSClient interface {
	GetDatapathType() (string, error)
	GetPMDPerfShow() (string, error)
}

var commonLabels = []string{"numa_id", "core_id"}

type perfMetric struct {
	desc      *prometheus.Desc
	valueType prometheus.ValueType
	ovsKey    string
}

var perfMetrics = []perfMetric{
	{
		desc:      prometheus.NewDesc("ovs_pmd_total_iterations", "Total number of PMD iterations", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "Iterations",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_idle_iterations", "Number of iterations where zero packets were received", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- idle iterations",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_busy_iterations", "Number of iterations spent processing packets", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- busy iterations",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_sleep_iterations", "Number of iterations spent sleeping", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- sleep iterations",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_sleep_microseconds", "Total time spent sleeping in microseconds", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "Sleep time (us)",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_rx_packets", "Number of packets received", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "Rx packets",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_tx_packets", "Number of packets transmitted", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "Tx packets",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_tx_batches", "Number of transmit batches", commonLabels, nil),
		valueType: prometheus.GaugeValue,
		ovsKey:    "Tx batches",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_datapath_passes", "Number of datapath passes", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "Datapath passes",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_total_upcalls", "Number of upcalls", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- Upcalls",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_lost_upcalls", "Number of lost upcalls (unrecoverable packet drops)", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- Lost upcalls",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_emc_hits", "Number of EMC hits", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- EMC hits",
	},
	{
		desc:      prometheus.NewDesc("ovs_pmd_megaflow_hits", "Number of megaflow hits", commonLabels, nil),
		valueType: prometheus.CounterValue,
		ovsKey:    "- Megaflow hits",
	},
}

var (
	perfUpDesc = prometheus.NewDesc(
		"ovs_pmd_perf_up",
		"1 if the perf collector successfully scraped OVS, 0 on error",
		nil, nil,
	)
	perfScrapeDurationDesc = prometheus.NewDesc(
		"ovs_pmd_perf_scrape_duration_seconds",
		"Time taken for the last perf scrape",
		nil, nil,
	)
)

type PerfCollector struct {
	client       OVSClient
	scrapeErrors prometheus.Counter
	mu           sync.Mutex
}

func New(client OVSClient) *PerfCollector {
	return &PerfCollector{
		client: client,
		scrapeErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "ovs_pmd_perf_scrape_errors_total",
			Help: "Total number of failed perf scrapes",
		}),
	}
}

func (c *PerfCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, m := range perfMetrics {
		ch <- m.desc
	}
	ch <- perfUpDesc
	ch <- perfScrapeDurationDesc
	c.scrapeErrors.Describe(ch)
}

func (c *PerfCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()

	start := time.Now()

	output, err := c.client.GetPMDPerfShow()
	if err != nil {
		klog.Errorf("failed to get pmd-perf-show: %v", err)
		ch <- prometheus.MustNewConstMetric(perfUpDesc, prometheus.GaugeValue, 0)
		c.scrapeErrors.Inc()
		c.scrapeErrors.Collect(ch)
		ch <- prometheus.MustNewConstMetric(perfScrapeDurationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
		return
	}

	ch <- prometheus.MustNewConstMetric(perfUpDesc, prometheus.GaugeValue, 1)

	if output != "" {
		pmds := perfparser.Parse(output)
		for _, pmd := range pmds {
			numaID := strconv.Itoa(pmd.NumaID)
			coreID := strconv.Itoa(pmd.CoreID)

			for _, m := range perfMetrics {
				if val, ok := pmd.Stats[m.ovsKey]; ok {
					ch <- prometheus.MustNewConstMetric(m.desc, m.valueType, float64(val), numaID, coreID)
				}
			}
		}
	}

	c.scrapeErrors.Collect(ch)
	ch <- prometheus.MustNewConstMetric(perfScrapeDurationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
}
