package ovsclient

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openshift/ovs-pmd-exporter/pkg/appctl"
)

type mockAppCtl struct {
	calls   []mockCall
	callIdx int
	mu      sync.Mutex
}

type mockCall struct {
	output string
	err    error
}

func (m *mockAppCtl) Call(_ string, method string, _ appctl.Dialer, _ ...string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.callIdx >= len(m.calls) {
		return "", fmt.Errorf("unexpected call #%d to method %s", m.callIdx, method)
	}
	call := m.calls[m.callIdx]
	m.callIdx++
	return call.output, call.err
}

type recordingAppCtl struct {
	mockAppCtl
	recorded []recordedCall
}

type recordedCall struct {
	method string
	args   []string
}

func (r *recordingAppCtl) Call(runDir string, method string, dialer appctl.Dialer, args ...string) (string, error) {
	r.mu.Lock()
	argsCopy := make([]string, len(args))
	copy(argsCopy, args)
	r.recorded = append(r.recorded, recordedCall{method: method, args: argsCopy})
	r.mu.Unlock()
	return r.mockAppCtl.Call(runDir, method, dialer, args...)
}

func TestNewClient(t *testing.T) {
	c := New("/var/run/openvswitch", 60)
	if c.runDir != "/var/run/openvswitch" {
		t.Errorf("expected runDir /var/run/openvswitch, got %s", c.runDir)
	}
	if c.scrapeSeconds != 60 {
		t.Errorf("expected scrapeSeconds 60, got %d", c.scrapeSeconds)
	}
	if c.appctl == nil {
		t.Error("expected default appctl, got nil")
	}
}

func TestNewWithAppCtl(t *testing.T) {
	a := &mockAppCtl{}
	c := NewWithAppCtl("/tmp", 30, a)
	if c.runDir != "/tmp" {
		t.Errorf("expected runDir /tmp, got %s", c.runDir)
	}
	if c.scrapeSeconds != 30 {
		t.Errorf("expected scrapeSeconds 30, got %d", c.scrapeSeconds)
	}
}

func TestGetDatapathType(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		err      error
		expected string
		wantErr  bool
	}{
		{
			name:     "returns netdev from dpif/show",
			output:   "netdev@ovs-netdev: hit:1234 missed:56\n  br-int:\n",
			expected: DatapathNetdev,
		},
		{
			name:     "returns system from dpif/show",
			output:   "system@ovs-system: hit:1234 missed:56\n  br-int:\n",
			expected: DatapathKernel,
		},
		{
			name:     "returns system for empty output",
			output:   "\n",
			expected: DatapathKernel,
		},
		{
			name:     "returns system when no @ in output",
			output:   "some unrecognized output\n",
			expected: DatapathKernel,
		},
		{
			name:    "command failure",
			err:     fmt.Errorf("rpc call dpif/show: connection refused"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &mockAppCtl{calls: []mockCall{{output: tt.output, err: tt.err}}}
			c := NewWithAppCtl("/tmp", 60, a)

			dt, err := c.GetDatapathType()
			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if dt != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, dt)
			}
		})
	}
}

func TestGetDatapathTypeCache(t *testing.T) {
	a := &mockAppCtl{calls: []mockCall{
		{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
	}}
	c := NewWithAppCtl("/tmp", 60, a)

	dt1, err := c.GetDatapathType()
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if dt1 != DatapathNetdev {
		t.Errorf("first call: expected netdev, got %s", dt1)
	}

	dt2, err := c.GetDatapathType()
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if dt2 != DatapathNetdev {
		t.Errorf("second call: expected netdev, got %s", dt2)
	}

	a.mu.Lock()
	calls := a.callIdx
	a.mu.Unlock()
	if calls != 1 {
		t.Errorf("expected 1 appctl call (cached), got %d", calls)
	}
}

func TestGetDatapathTypeCacheExpiry(t *testing.T) {
	a := &mockAppCtl{calls: []mockCall{
		{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
		{output: "system@ovs-system: hit:0 missed:0\n"},
	}}
	c := NewWithAppCtl("/tmp", 60, a)

	_, err := c.GetDatapathType()
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	c.mu.Lock()
	c.lastTypeCheck = time.Now().Add(-6 * time.Minute)
	c.mu.Unlock()

	dt, err := c.GetDatapathType()
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if dt != DatapathKernel {
		t.Errorf("expected system after cache expiry, got %s", dt)
	}

	a.mu.Lock()
	calls := a.callIdx
	a.mu.Unlock()
	if calls != 2 {
		t.Errorf("expected 2 appctl calls after cache expiry, got %d", calls)
	}
}

func TestGetPMDRxqShow(t *testing.T) {
	t.Run("calls appctl on netdev", func(t *testing.T) {
		pmdOutput := "pmd thread numa_id 0 core_id 4:\n  isolated : false\n"
		a := &recordingAppCtl{
			mockAppCtl: mockAppCtl{calls: []mockCall{
				{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
				{output: pmdOutput},
			}},
		}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != pmdOutput {
			t.Errorf("expected PMD output, got %q", out)
		}

		a.mu.Lock()
		defer a.mu.Unlock()
		if len(a.recorded) != 2 {
			t.Fatalf("expected 2 calls, got %d", len(a.recorded))
		}
		if a.recorded[0].method != "dpif/show" {
			t.Errorf("first call: expected dpif/show, got %s", a.recorded[0].method)
		}
		if a.recorded[1].method != "dpif-netdev/pmd-rxq-show" {
			t.Errorf("second call: expected dpif-netdev/pmd-rxq-show, got %s", a.recorded[1].method)
		}
	})

	t.Run("returns empty on kernel datapath", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{output: "system@ovs-system: hit:0 missed:0\n"},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "" {
			t.Errorf("expected empty string for kernel datapath, got %q", out)
		}
	})

	t.Run("includes -secs flag when scrapeSeconds > 0", func(t *testing.T) {
		a := &recordingAppCtl{
			mockAppCtl: mockAppCtl{calls: []mockCall{
				{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
				{output: "output\n"},
			}},
		}
		c := NewWithAppCtl("/tmp", 30, a)

		_, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		a.mu.Lock()
		defer a.mu.Unlock()
		appctlArgs := a.recorded[1].args
		found := false
		for _, arg := range appctlArgs {
			if arg == "-secs 30" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected -secs 30 in args, got %v", appctlArgs)
		}
	})

	t.Run("omits -secs flag when scrapeSeconds is 0", func(t *testing.T) {
		a := &recordingAppCtl{
			mockAppCtl: mockAppCtl{calls: []mockCall{
				{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
				{output: "output\n"},
			}},
		}
		c := NewWithAppCtl("/tmp", 0, a)

		_, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		a.mu.Lock()
		defer a.mu.Unlock()
		appctlArgs := a.recorded[1].args
		for _, arg := range appctlArgs {
			if arg == "-secs 0" {
				t.Errorf("should not include -secs 0 in args, got %v", appctlArgs)
			}
		}
	})

	t.Run("returns error on appctl failure", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
			{err: fmt.Errorf("rpc call failed")},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		_, err := c.GetPMDRxqShow()
		if err == nil {
			t.Error("expected error, got nil")
		}
	})

	t.Run("returns error when GetDatapathType fails", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{err: fmt.Errorf("rpc error")},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		_, err := c.GetPMDRxqShow()
		if err == nil {
			t.Error("expected error, got nil")
		}
	})
}

func TestGetPMDPerfShow(t *testing.T) {
	t.Run("returns perf output on netdev", func(t *testing.T) {
		perfOutput := "pmd thread numa_id 0 core_id 4:\n  Iterations: 1000\n"
		a := &mockAppCtl{calls: []mockCall{
			{output: "netdev@ovs-netdev: hit:0 missed:0\n"},
			{output: perfOutput},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.GetPMDPerfShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != perfOutput {
			t.Errorf("expected perf output, got %q", out)
		}
	})

	t.Run("returns empty on kernel datapath", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{output: "system@ovs-system: hit:0 missed:0\n"},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.GetPMDPerfShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "" {
			t.Errorf("expected empty string, got %q", out)
		}
	})
}

func TestParseDatapathType(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expected string
	}{
		{"netdev datapath", "netdev@ovs-netdev: hit:1234 missed:56\n  br-int:\n", DatapathNetdev},
		{"system datapath", "system@ovs-system: hit:0 missed:0\n  br-int:\n", DatapathKernel},
		{"empty output", "", DatapathKernel},
		{"no @ sign", "something else", DatapathKernel},
		{"unknown prefix", "custom@something: hit:0 missed:0\n", DatapathKernel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseDatapathType(tt.output)
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

func TestCallWithRetry(t *testing.T) {
	t.Run("succeeds on first attempt", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{output: "ok"},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.callWithRetry("test-method")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ok" {
			t.Errorf("expected 'ok', got %q", out)
		}
	})

	t.Run("retries on connection refused then succeeds", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{err: fmt.Errorf("dial: connection refused")},
			{output: "ok"},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		out, err := c.callWithRetry("test-method")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ok" {
			t.Errorf("expected 'ok', got %q", out)
		}
	})

	t.Run("does not retry on non-connection error", func(t *testing.T) {
		a := &mockAppCtl{calls: []mockCall{
			{err: fmt.Errorf("permission denied")},
		}}
		c := NewWithAppCtl("/tmp", 60, a)

		_, err := c.callWithRetry("test-method")
		if err == nil {
			t.Error("expected error, got nil")
		}

		a.mu.Lock()
		calls := a.callIdx
		a.mu.Unlock()
		if calls != 1 {
			t.Errorf("expected 1 call (no retry), got %d", calls)
		}
	})
}
