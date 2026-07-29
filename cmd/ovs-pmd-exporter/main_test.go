package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openshift/ovs-pmd-exporter/pkg/collector"
	"github.com/openshift/ovs-pmd-exporter/pkg/perfcollector"
	"github.com/prometheus/client_golang/prometheus"
)

type mockOVSClient struct {
	datapathType string
	dtErr        error
	pmdOutput    string
	pmdErr       error
	perfOutput   string
	perfErr      error
	vswitchdPID  int
	pidErr       error
}

func (m *mockOVSClient) GetDatapathType() (string, error) {
	return m.datapathType, m.dtErr
}

func (m *mockOVSClient) GetPMDRxqShow() (string, error) {
	return m.pmdOutput, m.pmdErr
}

func (m *mockOVSClient) GetPMDPerfShow() (string, error) {
	return m.perfOutput, m.perfErr
}

func (m *mockOVSClient) GetVswitchdPID() (int, error) {
	return m.vswitchdPID, m.pidErr
}

func setupTestServer(client *mockOVSClient) (*http.ServeMux, *collector.PMDCollector) {
	col := collector.New(client, "")
	perfCol := perfcollector.New(client)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)
	reg.MustRegister(perfCol)
	mux := newMux(reg, col)
	return mux, col
}

func TestHealthzEndpoint(t *testing.T) {
	mux, _ := setupTestServer(&mockOVSClient{datapathType: "system"})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode body: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("expected status ok, got %s", body["status"])
	}

	ct := rec.Header().Get("Content-Type")
	if ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", ct)
	}
}

func TestReadyzNotReady(t *testing.T) {
	mux, _ := setupTestServer(&mockOVSClient{datapathType: "system"})

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}

	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode body: %v", err)
	}
	if body["status"] != "not ready" {
		t.Errorf("expected status 'not ready', got %s", body["status"])
	}
}

func TestReadyzReady(t *testing.T) {
	mux, col := setupTestServer(&mockOVSClient{datapathType: "system"})

	ch := make(chan prometheus.Metric, 100)
	col.Collect(ch)
	close(ch)
	for range ch {
	}

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode body: %v", err)
	}
	if body["status"] != "ready" {
		t.Errorf("expected status 'ready', got %s", body["status"])
	}
}

func TestMetricsEndpoint(t *testing.T) {
	mux, _ := setupTestServer(&mockOVSClient{datapathType: "system"})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	body := rec.Body.String()

	expectedMetrics := []string{
		"ovs_pmd_up",
		"ovs_pmd_datapath_type",
		"ovs_pmd_scrape_duration_seconds",
		"ovs_pmd_scrape_errors_total",
		"ovs_pmd_perf_up",
		"ovs_pmd_perf_scrape_errors_total",
	}

	for _, m := range expectedMetrics {
		if !strings.Contains(body, m) {
			t.Errorf("expected /metrics to contain %q", m)
		}
	}
}

func TestMetricsKernelDatapath(t *testing.T) {
	mux, _ := setupTestServer(&mockOVSClient{datapathType: "system"})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	body := rec.Body.String()

	if !strings.Contains(body, `ovs_pmd_up 1`) {
		t.Error("expected ovs_pmd_up 1 in output")
	}
	if !strings.Contains(body, `ovs_pmd_datapath_type{type="system"} 1`) {
		t.Error("expected ovs_pmd_datapath_type{type=\"system\"} 1 in output")
	}
	if strings.Contains(body, "ovs_pmd_assigned_queues") {
		t.Error("should not contain ovs_pmd_assigned_queues on kernel datapath")
	}
}

func TestMetricsNetdevDatapath(t *testing.T) {
	pmdOutput := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70 %
  overhead: 11 %`

	mux, _ := setupTestServer(&mockOVSClient{
		datapathType: "netdev",
		pmdOutput:    pmdOutput,
		pidErr:       fmt.Errorf("no pid"),
	})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	body := rec.Body.String()

	expected := []string{
		`ovs_pmd_up 1`,
		`ovs_pmd_datapath_type{type="netdev"} 1`,
		`ovs_pmd_assigned_queues{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 1`,
		`ovs_pmd_rxq_usage_ratio{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 70`,
		`ovs_pmd_rxq_enabled{core_id="4",numa_id="0",port="dpdk0",queue_id="0"} 1`,
		`ovs_pmd_cpu_isolated{core_id="4",numa_id="0"} 0`,
		`ovs_pmd_cpu_overhead{core_id="4",numa_id="0"} 11`,
	}

	for _, line := range expected {
		if !strings.Contains(body, line) {
			t.Errorf("expected /metrics to contain %q", line)
		}
	}
}

func TestMetricsWithPerfData(t *testing.T) {
	perfOutput := `pmd thread numa_id 0 core_id 4:
  Iterations:         1000
  - Lost upcalls:     5
  Rx packets:         2000`

	mux, _ := setupTestServer(&mockOVSClient{
		datapathType: "netdev",
		pmdOutput:    "",
		perfOutput:   perfOutput,
		pidErr:       fmt.Errorf("no pid"),
	})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	body := rec.Body.String()

	expected := []string{
		`ovs_pmd_total_iterations{core_id="4",numa_id="0"} 1000`,
		`ovs_pmd_lost_upcalls{core_id="4",numa_id="0"} 5`,
		`ovs_pmd_rx_packets{core_id="4",numa_id="0"} 2000`,
		`ovs_pmd_perf_up 1`,
	}

	for _, line := range expected {
		if !strings.Contains(body, line) {
			t.Errorf("expected /metrics to contain %q", line)
		}
	}
}
