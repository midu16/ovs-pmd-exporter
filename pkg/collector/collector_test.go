package collector

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type mockClient struct {
	datapathType string
	dtErr        error
	pmdOutput    string
	pmdErr       error
}

func (m *mockClient) GetDatapathType() (string, error) {
	return m.datapathType, m.dtErr
}

func (m *mockClient) GetPMDRxqShow() (string, error) {
	return m.pmdOutput, m.pmdErr
}

type OVSClient interface {
	GetDatapathType() (string, error)
	GetPMDRxqShow() (string, error)
}

func newTestCollector(client OVSClient) *testPMDCollector {
	return &testPMDCollector{client: client}
}

type testPMDCollector struct {
	client       OVSClient
	scrapeErrors prometheus.Counter
}

func init() {
	_ = newTestCollector(&mockClient{})
}

func TestCollectorMetricNames(t *testing.T) {
	descs := []*prometheus.Desc{
		assignedQueuesDesc,
		rxqUsageDesc,
		rxqEnabledDesc,
		cpuIsolatedDesc,
		cpuOverheadDesc,
		upDesc,
		datapathTypeDesc,
		scrapeDurationDesc,
	}

	expectedNames := []string{
		"ovs_pmd_assigned_queues",
		"ovs_pmd_rxq_usage_ratio",
		"ovs_pmd_rxq_enabled",
		"ovs_pmd_cpu_isolated",
		"ovs_pmd_cpu_overhead",
		"ovs_pmd_up",
		"ovs_pmd_datapath_type",
		"ovs_pmd_scrape_duration_seconds",
	}

	for i, desc := range descs {
		s := desc.String()
		if !strings.Contains(s, expectedNames[i]) {
			t.Errorf("desc[%d]: expected to contain %q, got %q", i, expectedNames[i], s)
		}
	}
}

func TestScrapeErrorCounter(t *testing.T) {
	counter := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "ovs_pmd_scrape_errors_total",
		Help: "Total number of failed OVS scrapes",
	})

	counter.Inc()
	counter.Inc()

	expected := `
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 2
	`

	if err := testutil.CollectAndCompare(counter, strings.NewReader(expected)); err != nil {
		t.Errorf("unexpected metric: %v", err)
	}
}
