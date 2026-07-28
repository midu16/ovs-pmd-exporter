package ovsclient

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

type mockRunner struct {
	calls   []mockCall
	callIdx int
	mu      sync.Mutex
}

type mockCall struct {
	output []byte
	err    error
}

func (m *mockRunner) Run(_ context.Context, _ string, _ ...string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.callIdx >= len(m.calls) {
		return nil, fmt.Errorf("unexpected call #%d", m.callIdx)
	}
	call := m.calls[m.callIdx]
	m.callIdx++
	return call.output, call.err
}

type recordingRunner struct {
	mockRunner
	recorded []recordedCall
}

type recordedCall struct {
	name string
	args []string
}

func (r *recordingRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	argsCopy := make([]string, len(args))
	copy(argsCopy, args)
	r.recorded = append(r.recorded, recordedCall{name: name, args: argsCopy})
	r.mu.Unlock()
	return r.mockRunner.Run(ctx, name, args...)
}

func TestNewClient(t *testing.T) {
	c := New("/var/run/openvswitch", 60)
	if c.runDir != "/var/run/openvswitch" {
		t.Errorf("expected runDir /var/run/openvswitch, got %s", c.runDir)
	}
	if c.scrapeSeconds != 60 {
		t.Errorf("expected scrapeSeconds 60, got %d", c.scrapeSeconds)
	}
	if c.runner == nil {
		t.Error("expected default runner, got nil")
	}
}

func TestNewWithRunner(t *testing.T) {
	r := &mockRunner{}
	c := NewWithRunner("/tmp", 30, r)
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
			name:     "returns netdev",
			output:   "netdev\n",
			expected: DatapathNetdev,
		},
		{
			name:     "returns system for empty",
			output:   "\n",
			expected: DatapathKernel,
		},
		{
			name:     "returns system for quoted empty",
			output:   "\"\"\n",
			expected: DatapathKernel,
		},
		{
			name:     "strips quotes from netdev",
			output:   "\"netdev\"\n",
			expected: DatapathNetdev,
		},
		{
			name:     "handles whitespace",
			output:   "  netdev  \n",
			expected: DatapathNetdev,
		},
		{
			name:    "command failure",
			err:     fmt.Errorf("exit status 1"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &mockRunner{calls: []mockCall{{output: []byte(tt.output), err: tt.err}}}
			c := NewWithRunner("/tmp", 60, r)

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
	r := &mockRunner{calls: []mockCall{
		{output: []byte("netdev\n")},
	}}
	c := NewWithRunner("/tmp", 60, r)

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

	r.mu.Lock()
	calls := r.callIdx
	r.mu.Unlock()
	if calls != 1 {
		t.Errorf("expected 1 runner call (cached), got %d", calls)
	}
}

func TestGetDatapathTypeCacheExpiry(t *testing.T) {
	r := &mockRunner{calls: []mockCall{
		{output: []byte("netdev\n")},
		{output: []byte("system\n")},
	}}
	c := NewWithRunner("/tmp", 60, r)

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

	r.mu.Lock()
	calls := r.callIdx
	r.mu.Unlock()
	if calls != 2 {
		t.Errorf("expected 2 runner calls after cache expiry, got %d", calls)
	}
}

func TestGetPMDRxqShow(t *testing.T) {
	t.Run("calls appctl on netdev", func(t *testing.T) {
		pmdOutput := "pmd thread numa_id 0 core_id 4:\n  isolated : false\n"
		r := &recordingRunner{
			mockRunner: mockRunner{calls: []mockCall{
				{output: []byte("netdev\n")},
				{output: []byte(pmdOutput)},
			}},
		}
		c := NewWithRunner("/tmp", 60, r)

		out, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != pmdOutput {
			t.Errorf("expected PMD output, got %q", out)
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.recorded) != 2 {
			t.Fatalf("expected 2 calls, got %d", len(r.recorded))
		}
		if r.recorded[0].name != "ovs-vsctl" {
			t.Errorf("first call: expected ovs-vsctl, got %s", r.recorded[0].name)
		}
		if r.recorded[1].name != "ovs-appctl" {
			t.Errorf("second call: expected ovs-appctl, got %s", r.recorded[1].name)
		}
	})

	t.Run("returns empty on kernel datapath", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("\n")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		out, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "" {
			t.Errorf("expected empty string for kernel datapath, got %q", out)
		}
	})

	t.Run("includes -secs flag when scrapeSeconds > 0", func(t *testing.T) {
		r := &recordingRunner{
			mockRunner: mockRunner{calls: []mockCall{
				{output: []byte("netdev\n")},
				{output: []byte("output\n")},
			}},
		}
		c := NewWithRunner("/tmp", 30, r)

		_, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		appctlArgs := r.recorded[1].args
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
		r := &recordingRunner{
			mockRunner: mockRunner{calls: []mockCall{
				{output: []byte("netdev\n")},
				{output: []byte("output\n")},
			}},
		}
		c := NewWithRunner("/tmp", 0, r)

		_, err := c.GetPMDRxqShow()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		appctlArgs := r.recorded[1].args
		for _, arg := range appctlArgs {
			if arg == "-secs 0" {
				t.Errorf("should not include -secs 0 in args, got %v", appctlArgs)
			}
		}
	})

	t.Run("returns error on appctl failure", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("netdev\n")},
			{output: []byte("error output"), err: fmt.Errorf("exit status 1")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		_, err := c.GetPMDRxqShow()
		if err == nil {
			t.Error("expected error, got nil")
		}
	})

	t.Run("returns error when GetDatapathType fails", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("error"), err: fmt.Errorf("exit status 1")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		_, err := c.GetPMDRxqShow()
		if err == nil {
			t.Error("expected error, got nil")
		}
	})
}

func TestRunCommandRetry(t *testing.T) {
	t.Run("succeeds on first attempt", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("ok\n")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		ctx := context.Background()
		out, err := c.runCommand(ctx, "test-cmd", "arg1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ok\n" {
			t.Errorf("expected 'ok\\n', got %q", out)
		}
	})

	t.Run("retries on connection refused then succeeds", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("Connection refused"), err: fmt.Errorf("exit status 1")},
			{output: []byte("ok\n")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		ctx := context.Background()
		out, err := c.runCommand(ctx, "test-cmd")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ok\n" {
			t.Errorf("expected 'ok\\n', got %q", out)
		}
	})

	t.Run("does not retry on non-connection-refused error", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("permission denied"), err: fmt.Errorf("exit status 1")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		ctx := context.Background()
		_, err := c.runCommand(ctx, "test-cmd")
		if err == nil {
			t.Error("expected error, got nil")
		}

		r.mu.Lock()
		calls := r.callIdx
		r.mu.Unlock()
		if calls != 1 {
			t.Errorf("expected 1 call (no retry), got %d", calls)
		}
	})

	t.Run("context cancellation stops retry", func(t *testing.T) {
		r := &mockRunner{calls: []mockCall{
			{output: []byte("Connection refused"), err: fmt.Errorf("exit status 1")},
			{output: []byte("Connection refused"), err: fmt.Errorf("exit status 1")},
			{output: []byte("Connection refused"), err: fmt.Errorf("exit status 1")},
		}}
		c := NewWithRunner("/tmp", 60, r)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := c.runCommand(ctx, "test-cmd")
		if err == nil {
			t.Error("expected error, got nil")
		}
	})
}
