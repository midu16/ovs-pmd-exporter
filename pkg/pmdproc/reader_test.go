package pmdproc

import (
	"os"
	"path/filepath"
	"testing"
)

func setupProcFS(t *testing.T, pid string, threads map[string]string) string {
	t.Helper()
	procDir := t.TempDir()
	taskDir := filepath.Join(procDir, pid, "task")

	for tid, status := range threads {
		dir := filepath.Join(taskDir, tid)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(status), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return procDir
}

func TestReadPMDStatsNormalPMDs(t *testing.T) {
	threads := map[string]string{
		"1001": `Name:	pmd-c04/id:4
State:	R (running)
Cpus_allowed_list:	4
Mems_allowed_list:	0
voluntary_ctxt_switches:	100
nonvoluntary_ctxt_switches:	5
`,
		"1002": `Name:	pmd-c08/id:8
State:	R (running)
Cpus_allowed_list:	8
Mems_allowed_list:	1
voluntary_ctxt_switches:	200
nonvoluntary_ctxt_switches:	10
`,
	}

	procDir := setupProcFS(t, "999", threads)
	stats, err := ReadPMDStats(procDir, 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("expected 2 PMD stats, got %d", len(stats))
	}

	s4, ok := stats[4]
	if !ok {
		t.Fatal("missing stats for core 4")
	}
	if s4.CtxSwitches != 100 {
		t.Errorf("core 4 ctx switches: expected 100, got %d", s4.CtxSwitches)
	}
	if s4.NonVolCtxSwitches != 5 {
		t.Errorf("core 4 nonvol ctx switches: expected 5, got %d", s4.NonVolCtxSwitches)
	}

	s8, ok := stats[8]
	if !ok {
		t.Fatal("missing stats for core 8")
	}
	if s8.CtxSwitches != 200 {
		t.Errorf("core 8 ctx switches: expected 200, got %d", s8.CtxSwitches)
	}
	if s8.NonVolCtxSwitches != 10 {
		t.Errorf("core 8 nonvol ctx switches: expected 10, got %d", s8.NonVolCtxSwitches)
	}
}

func TestReadPMDStatsFiltersNonPMD(t *testing.T) {
	threads := map[string]string{
		"1001": `Name:	pmd-c04/id:4
Cpus_allowed_list:	4
voluntary_ctxt_switches:	100
nonvoluntary_ctxt_switches:	5
`,
		"1002": `Name:	handler4
Cpus_allowed_list:	2
voluntary_ctxt_switches:	500
nonvoluntary_ctxt_switches:	50
`,
		"1003": `Name:	revalidator3
Cpus_allowed_list:	3
voluntary_ctxt_switches:	300
nonvoluntary_ctxt_switches:	30
`,
	}

	procDir := setupProcFS(t, "999", threads)
	stats, err := ReadPMDStats(procDir, 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("expected 1 PMD stat (non-PMD threads filtered), got %d", len(stats))
	}

	if _, ok := stats[4]; !ok {
		t.Error("expected stats for core 4")
	}
}

func TestReadPMDStatsEmptyTaskDir(t *testing.T) {
	procDir := t.TempDir()
	taskDir := filepath.Join(procDir, "999", "task")
	if err := os.MkdirAll(taskDir, 0755); err != nil {
		t.Fatal(err)
	}

	stats, err := ReadPMDStats(procDir, 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stats) != 0 {
		t.Errorf("expected 0 stats for empty task dir, got %d", len(stats))
	}
}

func TestReadPMDStatsPIDNotFound(t *testing.T) {
	procDir := t.TempDir()
	_, err := ReadPMDStats(procDir, 999)
	if err == nil {
		t.Error("expected error for missing PID directory")
	}
}

func TestReadPMDStatsMissingStatusFile(t *testing.T) {
	procDir := t.TempDir()
	taskDir := filepath.Join(procDir, "999", "task", "1001")
	if err := os.MkdirAll(taskDir, 0755); err != nil {
		t.Fatal(err)
	}

	stats, err := ReadPMDStats(procDir, 999)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stats) != 0 {
		t.Errorf("expected 0 stats when status file missing, got %d", len(stats))
	}
}

func TestParseStatus(t *testing.T) {
	t.Run("valid pmd thread", func(t *testing.T) {
		content := `Name:	pmd-c04/id:4
State:	R (running)
Cpus_allowed_list:	4
Mems_allowed_list:	0
voluntary_ctxt_switches:	150
nonvoluntary_ctxt_switches:	25
`
		f := filepath.Join(t.TempDir(), "status")
		if err := os.WriteFile(f, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		stat, err := parseStatus(f)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stat.CoreID != 4 {
			t.Errorf("expected core 4, got %d", stat.CoreID)
		}
		if stat.CtxSwitches != 150 {
			t.Errorf("expected 150 ctx switches, got %d", stat.CtxSwitches)
		}
		if stat.NonVolCtxSwitches != 25 {
			t.Errorf("expected 25 nonvol ctx switches, got %d", stat.NonVolCtxSwitches)
		}
	})

	t.Run("non-pmd thread returns error", func(t *testing.T) {
		content := `Name:	handler4
Cpus_allowed_list:	2
voluntary_ctxt_switches:	500
nonvoluntary_ctxt_switches:	50
`
		f := filepath.Join(t.TempDir(), "status")
		if err := os.WriteFile(f, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		_, err := parseStatus(f)
		if err != errNotPMD {
			t.Errorf("expected errNotPMD, got %v", err)
		}
	})

	t.Run("missing file returns error", func(t *testing.T) {
		_, err := parseStatus("/nonexistent/path/status")
		if err == nil {
			t.Error("expected error for missing file")
		}
	})
}
