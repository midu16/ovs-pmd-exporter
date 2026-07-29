package perfcollector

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
	perfOutput   string
	perfErr      error
}

func (m *mockClient) GetDatapathType() (string, error) {
	return m.datapathType, m.dtErr
}

func (m *mockClient) GetPMDPerfShow() (string, error) {
	return m.perfOutput, m.perfErr
}

func TestPerfCollectorDescribe(t *testing.T) {
	col := New(&mockClient{})
	ch := make(chan *prometheus.Desc, 50)
	col.Describe(ch)
	close(ch)

	var count int
	for range ch {
		count++
	}
	// 13 perf metrics + perfUp + perfScrapeDuration + scrapeErrors = 16
	if count != 16 {
		t.Errorf("expected 16 descriptors, got %d", count)
	}
}

func TestPerfCollectorNetdevSuccess(t *testing.T) {
	perfOutput := `pmd thread numa_id 0 core_id 4:
  Iterations:         1000  (2.35 us/it)
  - Used TSC cycles:  99999  ( 99.8 % of total cycles)
  - idle iterations:  100  (  7.3 % of used cycles)
  - busy iterations:  900  ( 92.7 % of used cycles)
  - sleep iterations: 0  (  0.0 % of iterations)
  Sleep time (us):    0  (  0 us/iteration avg.)
  Rx packets:         5000  (3572 Kpps, 595 cycles/pkt)
  Datapath passes:    5000  (1.00 passes/pkt)
  - EMC hits:         4900  ( 99.6 %)
  - Megaflow hits:    100  (  0.4 %)
  - Upcalls:          2  (  0.0 %, 0.0 us/upcall)
  - Lost upcalls:     0  (  0.0 %)
  Tx packets:         5000  (3572 Kpps)
  Tx batches:         200  (31.06 pkts/batch)`

	col := New(&mockClient{perfOutput: perfOutput})

	expected := `
		# HELP ovs_pmd_total_iterations Total number of PMD iterations
		# TYPE ovs_pmd_total_iterations counter
		ovs_pmd_total_iterations{core_id="4",numa_id="0"} 1000
		# HELP ovs_pmd_idle_iterations Number of iterations where zero packets were received
		# TYPE ovs_pmd_idle_iterations counter
		ovs_pmd_idle_iterations{core_id="4",numa_id="0"} 100
		# HELP ovs_pmd_busy_iterations Number of iterations spent processing packets
		# TYPE ovs_pmd_busy_iterations counter
		ovs_pmd_busy_iterations{core_id="4",numa_id="0"} 900
		# HELP ovs_pmd_sleep_iterations Number of iterations spent sleeping
		# TYPE ovs_pmd_sleep_iterations counter
		ovs_pmd_sleep_iterations{core_id="4",numa_id="0"} 0
		# HELP ovs_pmd_sleep_microseconds Total time spent sleeping in microseconds
		# TYPE ovs_pmd_sleep_microseconds counter
		ovs_pmd_sleep_microseconds{core_id="4",numa_id="0"} 0
		# HELP ovs_pmd_rx_packets Number of packets received
		# TYPE ovs_pmd_rx_packets counter
		ovs_pmd_rx_packets{core_id="4",numa_id="0"} 5000
		# HELP ovs_pmd_tx_packets Number of packets transmitted
		# TYPE ovs_pmd_tx_packets counter
		ovs_pmd_tx_packets{core_id="4",numa_id="0"} 5000
		# HELP ovs_pmd_tx_batches Number of transmit batches
		# TYPE ovs_pmd_tx_batches gauge
		ovs_pmd_tx_batches{core_id="4",numa_id="0"} 200
		# HELP ovs_pmd_datapath_passes Number of datapath passes
		# TYPE ovs_pmd_datapath_passes counter
		ovs_pmd_datapath_passes{core_id="4",numa_id="0"} 5000
		# HELP ovs_pmd_total_upcalls Number of upcalls
		# TYPE ovs_pmd_total_upcalls counter
		ovs_pmd_total_upcalls{core_id="4",numa_id="0"} 2
		# HELP ovs_pmd_lost_upcalls Number of lost upcalls (unrecoverable packet drops)
		# TYPE ovs_pmd_lost_upcalls counter
		ovs_pmd_lost_upcalls{core_id="4",numa_id="0"} 0
		# HELP ovs_pmd_emc_hits Number of EMC hits
		# TYPE ovs_pmd_emc_hits counter
		ovs_pmd_emc_hits{core_id="4",numa_id="0"} 4900
		# HELP ovs_pmd_megaflow_hits Number of megaflow hits
		# TYPE ovs_pmd_megaflow_hits counter
		ovs_pmd_megaflow_hits{core_id="4",numa_id="0"} 100
		# HELP ovs_pmd_perf_up 1 if the perf collector successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_perf_up gauge
		ovs_pmd_perf_up 1
		# HELP ovs_pmd_perf_scrape_errors_total Total number of failed perf scrapes
		# TYPE ovs_pmd_perf_scrape_errors_total counter
		ovs_pmd_perf_scrape_errors_total 0
	`

	metricNames := []string{
		"ovs_pmd_total_iterations", "ovs_pmd_idle_iterations", "ovs_pmd_busy_iterations",
		"ovs_pmd_sleep_iterations", "ovs_pmd_sleep_microseconds", "ovs_pmd_rx_packets",
		"ovs_pmd_tx_packets", "ovs_pmd_tx_batches", "ovs_pmd_datapath_passes",
		"ovs_pmd_total_upcalls", "ovs_pmd_lost_upcalls", "ovs_pmd_emc_hits",
		"ovs_pmd_megaflow_hits", "ovs_pmd_perf_up", "ovs_pmd_perf_scrape_errors_total",
	}

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected), metricNames...); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestPerfCollectorEmptyOutput(t *testing.T) {
	col := New(&mockClient{perfOutput: ""})

	expected := `
		# HELP ovs_pmd_perf_up 1 if the perf collector successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_perf_up gauge
		ovs_pmd_perf_up 1
		# HELP ovs_pmd_perf_scrape_errors_total Total number of failed perf scrapes
		# TYPE ovs_pmd_perf_scrape_errors_total counter
		ovs_pmd_perf_scrape_errors_total 0
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_perf_up", "ovs_pmd_perf_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestPerfCollectorError(t *testing.T) {
	col := New(&mockClient{perfErr: fmt.Errorf("connection refused")})

	expected := `
		# HELP ovs_pmd_perf_up 1 if the perf collector successfully scraped OVS, 0 on error
		# TYPE ovs_pmd_perf_up gauge
		ovs_pmd_perf_up 0
		# HELP ovs_pmd_perf_scrape_errors_total Total number of failed perf scrapes
		# TYPE ovs_pmd_perf_scrape_errors_total counter
		ovs_pmd_perf_scrape_errors_total 1
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_perf_up", "ovs_pmd_perf_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestPerfCollectorScrapeErrorsAccumulate(t *testing.T) {
	col := New(&mockClient{perfErr: fmt.Errorf("fail")})

	for i := 0; i < 3; i++ {
		ch := make(chan prometheus.Metric, 100)
		col.Collect(ch)
		close(ch)
		for range ch {
		}
	}

	// CollectAndCompare calls Collect() once more internally, so total = 4
	expected := `
		# HELP ovs_pmd_perf_scrape_errors_total Total number of failed perf scrapes
		# TYPE ovs_pmd_perf_scrape_errors_total counter
		ovs_pmd_perf_scrape_errors_total 4
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_perf_scrape_errors_total"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}

func TestPerfCollectorConcurrency(t *testing.T) {
	col := New(&mockClient{perfOutput: ""})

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

func TestPerfCollectorMultiplePMDs(t *testing.T) {
	perfOutput := `pmd thread numa_id 0 core_id 4:
  Iterations:         1000
  - Lost upcalls:     5
pmd thread numa_id 1 core_id 8:
  Iterations:         2000
  - Lost upcalls:     0`

	col := New(&mockClient{perfOutput: perfOutput})

	expected := `
		# HELP ovs_pmd_total_iterations Total number of PMD iterations
		# TYPE ovs_pmd_total_iterations counter
		ovs_pmd_total_iterations{core_id="4",numa_id="0"} 1000
		ovs_pmd_total_iterations{core_id="8",numa_id="1"} 2000
		# HELP ovs_pmd_lost_upcalls Number of lost upcalls (unrecoverable packet drops)
		# TYPE ovs_pmd_lost_upcalls counter
		ovs_pmd_lost_upcalls{core_id="4",numa_id="0"} 5
		ovs_pmd_lost_upcalls{core_id="8",numa_id="1"} 0
	`

	if err := testutil.CollectAndCompare(col, strings.NewReader(expected),
		"ovs_pmd_total_iterations", "ovs_pmd_lost_upcalls"); err != nil {
		t.Errorf("unexpected metrics: %v", err)
	}
}
