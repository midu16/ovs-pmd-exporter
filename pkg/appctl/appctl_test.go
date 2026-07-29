package appctl

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestGetPidFromFile(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
		wantErr bool
	}{
		{name: "valid pid", content: "12345\n", want: 12345},
		{name: "valid pid no newline", content: "99", want: 99},
		{name: "pid with whitespace", content: "  678  \n", want: 678},
		{name: "empty file", content: "", wantErr: true},
		{name: "non-numeric", content: "abc\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "pid")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString(tt.content); err != nil {
				t.Fatal(err)
			}
			_ = f.Close()

			got, err := getPidFromFile(f.Name())
			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("expected %d, got %d", tt.want, got)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		_, err := getPidFromFile("/nonexistent/path")
		if err == nil {
			t.Error("expected error for missing file")
		}
	})
}

func TestGetPidFromCtlFiles(t *testing.T) {
	t.Run("single match", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.42.ctl"), nil, 0600); err != nil {
			t.Fatal(err)
		}

		pid, err := getPidFromCtlFiles(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pid != 42 {
			t.Errorf("expected 42, got %d", pid)
		}
	})

	t.Run("multiple matches takes first valid", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.100.ctl"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.200.ctl"), nil, 0600); err != nil {
			t.Fatal(err)
		}

		pid, err := getPidFromCtlFiles(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pid != 100 && pid != 200 {
			t.Errorf("expected 100 or 200, got %d", pid)
		}
	})

	t.Run("no matches", func(t *testing.T) {
		dir := t.TempDir()
		_, err := getPidFromCtlFiles(dir)
		if err == nil {
			t.Error("expected error for no ctl files")
		}
	})

	t.Run("non-matching ctl files", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ovn-controller.99.ctl"), nil, 0600); err != nil {
			t.Fatal(err)
		}

		_, err := getPidFromCtlFiles(dir)
		if err == nil {
			t.Error("expected error for non-matching ctl files")
		}
	})
}

func TestGetVswitchdPID(t *testing.T) {
	t.Run("from pid file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.pid"), []byte("555\n"), 0644); err != nil {
			t.Fatal(err)
		}

		pid, err := GetVswitchdPID(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pid != 555 {
			t.Errorf("expected 555, got %d", pid)
		}
	})

	t.Run("fallback to ctl files", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.777.ctl"), nil, 0600); err != nil {
			t.Fatal(err)
		}

		pid, err := GetVswitchdPID(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if pid != 777 {
			t.Errorf("expected 777, got %d", pid)
		}
	})

	t.Run("no pid source", func(t *testing.T) {
		dir := t.TempDir()
		_, err := GetVswitchdPID(dir)
		if err == nil {
			t.Error("expected error when no PID source available")
		}
	})
}

func TestCallWithMockDialer(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.pid"), []byte("1234\n"), 0644); err != nil {
		t.Fatal(err)
	}

	serverConn, clientConn := net.Pipe()

	go func() {
		defer func() { _ = serverConn.Close() }()
		var req map[string]any
		dec := json.NewDecoder(serverConn)
		enc := json.NewEncoder(serverConn)

		if err := dec.Decode(&req); err != nil {
			return
		}

		resp := map[string]any{
			"id":     req["id"],
			"result": "test output data",
			"error":  nil,
		}
		_ = enc.Encode(resp)
	}()

	dialer := func(network, address string) (net.Conn, error) {
		expectedSock := filepath.Join(dir, "ovs-vswitchd.1234.ctl")
		if address != expectedSock {
			t.Errorf("expected socket %s, got %s", expectedSock, address)
		}
		if network != "unix" {
			t.Errorf("expected unix network, got %s", network)
		}
		return clientConn, nil
	}

	result, err := Call(dir, "dpif-netdev/pmd-rxq-show", dialer)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "test output data" {
		t.Errorf("expected 'test output data', got %q", result)
	}
}

func TestCallDialError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ovs-vswitchd.pid"), []byte("1234\n"), 0644); err != nil {
		t.Fatal(err)
	}

	dialer := func(network, address string) (net.Conn, error) {
		return nil, fmt.Errorf("connection refused")
	}

	_, err := Call(dir, "test-method", dialer)
	if err == nil {
		t.Error("expected error on dial failure")
	}
}

func TestCallNoPID(t *testing.T) {
	dir := t.TempDir()

	_, err := Call(dir, "test-method", nil)
	if err == nil {
		t.Error("expected error when no PID available")
	}
}
