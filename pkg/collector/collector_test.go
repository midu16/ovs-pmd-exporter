package collector

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type mockClient struct {
	datapathType string
	dtErr        error
	pmdOutput    string
	pmdErr       error
	perfOutput   string
	perfErr      error
	vswitchdPID  int
	pidErr       error
}

func (m *mockClient) GetDatapathType() (string, error) {
	return m.datapathType, m.dtErr
}

func (m *mockClient) GetPMDRxqShow() (string, error) {
	return m.pmdOutput, m.pmdErr
}

func (m *mockClient) GetPMDPerfShow() (string, error) {
	return m.perfOutput, m.perfErr
}

func (m *mockClient) GetVswitchdPID() (int, error) {
	return m.vswitchdPID, m.pidErr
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
		ctxSwitchesDesc,
		nonVolCtxSwitchesDesc,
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
		"ovs_pmd_context_switches",
		"ovs_pmd_nonvol_context_switches",
	}

	for i, desc := range descs {
		s := desc.String()
		if !strings.Contains(s, expectedNames[i]) {
			t.Errorf("desc[%d]: expected to contain %q, got %q", i, expectedNames[i], s)
		}
	}
}

func TestDescribe(t *testing.T) {
	col := New(&mockClient{}, "")
	ch := make(chan *prometheus.Desc, 20)
	col.Describe(ch)
	close(ch)

	var count int
	for range ch {
		count++
	}
	if count != 11 {
		t.Errorf("expected 11 descriptors, got %d", count)
	}
}

func TestIsReady(t *testing.T) {
	t.Run("initially not ready", func(t *testing.T) {
		col := New(&mockClient{datapathType: "system"}, "")
		if col.IsReady() {
			t.Error("expected not ready initially")
		}
	})

	t.Run("ready after successful collect", func(t *testing.T) {
		col := New(&mockClient{datapathType: "system"}, "")

		ch := make(chan prometheus.Metric, 100)
		col.Collect(ch)
		close(ch)

		if !col.IsReady() {
			t.Error("expected ready after successful collect")
		}
	})
}

func TestCollectKernelDatapath(t *testing.T) {
	col := New(&mockClient{datapathType: "system"}, "")

	expected := `
		# HELP ovs_pmd_up 1 if the exporter successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_up gauge
		ovs_pmd_up 1
		# HELP ovs_pmd_datapath_type 1 for the active OVS datapath type
		# TYPE ovs_pmd_datapath_type gauge
		ovs_pmd_datapath_type{type="system"} 1
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 0
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_up", "ovs_pmd_datapath_type", "ovs_pmd_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectNetdevSuccess(t *testing.T) {
	pmdOutput := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70 %
  port: dpdk1             queue-id:  0 (enabled)   pmd usage: 30 %
  overhead: 11 %
pmd thread numa_id 1 core_id 8:
  isolated : true
  port: dpdk2             queue-id:  0 (enabled)   pmd usage: 55 %
  overhead:  3 %`

	col := New(&mockClient{datapathType: "netdev", pmdOutput: pmdOutput, pidErr: fmt.Errorf("no pid")}, "")

	expected := `
		# HELP ovs_pmd_assigned_queues 1 if this RX queue is assigned to this PMD thread
		# TYPE ovs_pmd_assigned_queues gauge
		ovs_pmd_assigned_queues{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 1
		ovs_pmd_assigned_queues{core_id="4",numa_id="0",port="dpdk1",queue_id="0"} 1
		ovs_pmd_assigned_queues{core_id="8",numa_id="1",port="dpdk2",queue_id="0"} 1
		# HELP ovs_pmd_cpu_isolated 1 if this PMD core is isolated, 0 otherwise
		# TYPE ovs_pmd_cpu_isolated gauge
		ovs_pmd_cpu_isolated{core_id="4",numa_id="0"} 0
		ovs_pmd_cpu_isolated{core_id="8",numa_id="1"} 1
		# HELP ovs_pmd_cpu_overhead PMD overhead percentage per core
		# TYPE ovs_pmd_cpu_overhead gauge
		ovs_pmd_cpu_overhead{core_id="4",numa_id="0"} 11
		ovs_pmd_cpu_overhead{core_id="8",numa_id="1"} 3
		# HELP ovs_pmd_datapath_type 1 for the active OVS datapath type
		# TYPE ovs_pmd_datapath_type gauge
		ovs_pmd_datapath_type{type="netdev"} 1
		# HELP ovs_pmd_rxq_enabled 1 if this RX queue is enabled, 0 if disabled
		# TYPE ovs_pmd_rxq_enabled gauge
		ovs_pmd_rxq_enabled{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 1
		ovs_pmd_rxq_enabled{core_id="4",numa_id="0",port="dpdk1",queue_id="0"} 1
		ovs_pmd_rxq_enabled{core_id="8",numa_id="1",port="dpdk2",queue_id="0"} 1
		# HELP ovs_pmd_rxq_usage_ratio PMD cycle usage percentage per RX queue (0-100)
		# TYPE ovs_pmd_rxq_usage_ratio gauge
		ovs_pmd_rxq_usage_ratio{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 70
		ovs_pmd_rxq_usage_ratio{core_id="4",numa_id="0",port="dpdk1",queue_id="0"} 30
		ovs_pmd_rxq_usage_ratio{core_id="8",numa_id="1",port="dpdk2",queue_id="0"} 55
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 0
		# HELP ovs_pmd_up 1 if the exporter successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_up gauge
		ovs_pmd_up 1
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_assigned_queues", "ovs_pmd_rxq_usage_ratio", "ovs_pmd_rxq_enabled",
		"ovs_pmd_cpu_isolated", "ovs_pmd_cpu_overhead", "ovs_pmd_up",
		"ovs_pmd_datapath_type", "ovs_pmd_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectDatapathError(t *testing.T) {
	col := New(&mockClient{dtErr: fmt.Errorf("connection refused")}, "")

	expected := `
		# HELP ovs_pmd_up 1 if the exporter successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_up gauge
		ovs_pmd_up 0
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 1
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_up", "ovs_pmd_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectPMDRxqShowError(t *testing.T) {
	col := New(&mockClient{
		datapathType: "netdev",
		pmdErr:       fmt.Errorf("appctl failed"),
	}, "")

	expected := `
		# HELP ovs_pmd_up 1 if the exporter successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_up gauge
		ovs_pmd_up 0
		# HELP ovs_pmd_datapath_type 1 for the active OVS datapath type
		# TYPE ovs_pmd_datapath_type gauge
		ovs_pmd_datapath_type{type="netdev"} 1
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 1
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_up", "ovs_pmd_datapath_type", "ovs_pmd_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectNotAvailUsage(t *testing.T) {
	pmdOutput := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 2:
  isolated : false
  port: p0                queue-id:  0 (enabled)   pmd usage: NOT AVAIL
  overhead: NOT AVAIL`

	col := New(&mockClient{datapathType: "netdev", pmdOutput: pmdOutput, pidErr: fmt.Errorf("no pid")}, "")

	expected := `
		# HELP ovs_pmd_assigned_queues 1 if this RX queue is assigned to this PMD thread
		# TYPE ovs_pmd_assigned_queues gauge
		ovs_pmd_assigned_queues{core_id="2",numa_id="0",port="p0",queue_id="0"} 1
		# HELP ovs_pmd_cpu_isolated 1 if this PMD core is isolated, 0 otherwise
		# TYPE ovs_pmd_cpu_isolated gauge
		ovs_pmd_cpu_isolated{core_id="2",numa_id="0"} 0
		# HELP ovs_pmd_rxq_enabled 1 if this RX queue is enabled, 0 if disabled
		# TYPE ovs_pmd_rxq_enabled gauge
		ovs_pmd_rxq_enabled{core_id="2",numa_id="0",port="p0",queue_id="0"} 1
		# HELP ovs_pmd_up 1 if the exporter successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_up gauge
		ovs_pmd_up 1
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_assigned_queues", "ovs_pmd_rxq_usage_ratio", "ovs_pmd_rxq_enabled",
		"ovs_pmd_cpu_isolated", "ovs_pmd_cpu_overhead", "ovs_pmd_up"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectDisabledQueue(t *testing.T) {
	pmdOutput := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 5:
  isolated : false
  port: dpdk0             queue-id:  1 (disabled)  pmd usage: 10 %
  overhead:  2 %`

	col := New(&mockClient{datapathType: "netdev", pmdOutput: pmdOutput, pidErr: fmt.Errorf("no pid")}, "")

	expected := `
		# HELP ovs_pmd_rxq_enabled 1 if this RX queue is enabled, 0 if disabled
		# TYPE ovs_pmd_rxq_enabled gauge
		ovs_pmd_rxq_enabled{core_id="5",numa_id="0",port="dpdk0",queue_id="1"} 0
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_rxq_enabled"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectOverheadNotAvail(t *testing.T) {
	pmdOutput := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 1 core_id 3:
  isolated : false
  overhead: NOT AVAIL`

	col := New(&mockClient{datapathType: "netdev", pmdOutput: pmdOutput, pidErr: fmt.Errorf("no pid")}, "")

	metrics := collectMetrics(t, col)

	for _, m := range metrics {
		if strings.Contains(m, "ovs_pmd_cpu_overhead") {
			t.Errorf("expected no cpu_overhead metric when NOT AVAIL, got %s", m)
		}
	}
}

func TestScrapeErrorsAccumulate(t *testing.T) {
	col := New(&mockClient{dtErr: fmt.Errorf("fail")}, "")

	for i := 0; i < 3; i++ {
		ch := make(chan prometheus.Metric, 100)
		col.Collect(ch)
		close(ch)
		for range ch {
		}
	}

	// CollectAndCompare calls Collect() once more internally, so total = 4
	expected := `
		# HELP ovs_pmd_scrape_errors_total Total number of failed OVS scrapes
		# TYPE ovs_pmd_scrape_errors_total counter
		ovs_pmd_scrape_errors_total 4
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestCollectConcurrency(t *testing.T) {
	col := New(&mockClient{datapathType: "system"}, "")

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch := make(chan prometheus.Metric, 100)
			col.Collect(ch)
			close(ch)
			for range ch {
			}
		}()
	}
	wg.Wait()
}

func TestCollectContextSwitchesSkippedWhenNoProcDir(t *testing.T) {
	pmdOutput := `pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70 %`

	col := New(&mockClient{datapathType: "netdev", pmdOutput: pmdOutput}, "")

	metrics := collectMetrics(t, col)
	for _, m := range metrics {
		if strings.Contains(m, "context_switches") {
			t.Errorf("should not emit context switch metrics without procDir, got %s", m)
		}
	}
}

func TestCollectContextSwitchesSkippedOnPIDError(t *testing.T) {
	pmdOutput := `pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70 %`

	col := New(&mockClient{
		datapathType: "netdev",
		pmdOutput:    pmdOutput,
		pidErr:       fmt.Errorf("no PID"),
	}, "/proc")

	metrics := collectMetrics(t, col)
	for _, m := range metrics {
		if strings.Contains(m, "context_switches") {
			t.Errorf("should not emit context switch metrics on PID error, got %s", m)
		}
	}
}

func collectMetrics(t *testing.T, col *PMDCollector) []string {
	t.Helper()
	ch := make(chan prometheus.Metric, 100)
	col.Collect(ch)
	close(ch)

	var lines []string
	for m := range ch {
		lines = append(lines, m.Desc().String())
	}
	return lines
}
