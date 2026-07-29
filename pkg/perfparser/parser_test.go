package perfparser

import (
	"sync"
	"testing"
)

func TestParseSinglePMD(t *testing.T) {
	input := `pmd thread numa_id 0 core_id 4:
  Iterations:         184304299142  (2.35 us/it)
  - Used TSC cycles:  997990776491190  ( 99.8 % of total cycles)
  - idle iterations:  157612371830  (  7.3 % of used cycles)
  - busy iterations:   26691927312  ( 92.7 % of used cycles)
  - sleep iterations:            0  (  0.0 % of iterations)
  Sleep time (us):               0  (  0 us/iteration avg.)
  Rx packets:         1553492231479  (3572 Kpps, 595 cycles/pkt)
  Datapath passes:    1553492231479  (1.00 passes/pkt)
  - PHWOL hits:                  0  (  0.0 %)
  - MFEX Opt hits:               0  (  0.0 %)
  - Simple Match hits:           0  (  0.0 %)
  - EMC hits:         1548027394828  ( 99.6 %)
  - SMC hits:                    0  (  0.0 %)
  - Megaflow hits:      5464836649  (  0.4 %, 1.00 subtbl lookups/hit)
  - Upcalls:                     2  (  0.0 %, 0.0 us/upcall)
  - Lost upcalls:                0  (  0.0 %)
  Tx packets:         1553492699287  (3572 Kpps)
  Tx batches:          50017523886  (31.06 pkts/batch)`

	results := Parse(input)
	if len(results) != 1 {
		t.Fatalf("expected 1 PMD, got %d", len(results))
	}

	pmd := results[0]
	if pmd.NumaID != 0 {
		t.Errorf("expected numa_id 0, got %d", pmd.NumaID)
	}
	if pmd.CoreID != 4 {
		t.Errorf("expected core_id 4, got %d", pmd.CoreID)
	}

	checks := map[string]uint64{
		"Iterations":         184304299142,
		"- idle iterations":  157612371830,
		"- busy iterations":  26691927312,
		"- sleep iterations": 0,
		"Sleep time (us)":    0,
		"Rx packets":         1553492231479,
		"Datapath passes":    1553492231479,
		"- EMC hits":         1548027394828,
		"- Megaflow hits":    5464836649,
		"- Upcalls":          2,
		"- Lost upcalls":     0,
		"Tx packets":         1553492699287,
		"Tx batches":         50017523886,
	}

	for name, expected := range checks {
		got, ok := pmd.Stats[name]
		if !ok {
			t.Errorf("missing stat %q", name)
			continue
		}
		if got != expected {
			t.Errorf("stat %q: expected %d, got %d", name, expected, got)
		}
	}
}

func TestParseMultiplePMDs(t *testing.T) {
	input := `pmd thread numa_id 0 core_id 4:
  Iterations:         100
  Rx packets:         200
pmd thread numa_id 1 core_id 8:
  Iterations:         300
  Rx packets:         400`

	results := Parse(input)
	if len(results) != 2 {
		t.Fatalf("expected 2 PMDs, got %d", len(results))
	}

	if results[0].NumaID != 0 || results[0].CoreID != 4 {
		t.Errorf("first PMD: expected numa 0 core 4, got numa %d core %d", results[0].NumaID, results[0].CoreID)
	}
	if results[0].Stats["Iterations"] != 100 {
		t.Errorf("first PMD iterations: expected 100, got %d", results[0].Stats["Iterations"])
	}

	if results[1].NumaID != 1 || results[1].CoreID != 8 {
		t.Errorf("second PMD: expected numa 1 core 8, got numa %d core %d", results[1].NumaID, results[1].CoreID)
	}
	if results[1].Stats["Rx packets"] != 400 {
		t.Errorf("second PMD Rx packets: expected 400, got %d", results[1].Stats["Rx packets"])
	}
}

func TestParseEmptyOutput(t *testing.T) {
	results := Parse("")
	if len(results) != 0 {
		t.Errorf("expected 0 PMDs for empty input, got %d", len(results))
	}
}

func TestParseMalformedLines(t *testing.T) {
	input := `some header text
pmd thread numa_id 0 core_id 2:
  this is not a stat line
  Iterations:         500
  also malformed
  Rx packets:         600`

	results := Parse(input)
	if len(results) != 1 {
		t.Fatalf("expected 1 PMD, got %d", len(results))
	}
	if len(results[0].Stats) != 2 {
		t.Errorf("expected 2 stats, got %d", len(results[0].Stats))
	}
}

func TestParseCRLF(t *testing.T) {
	input := "pmd thread numa_id 0 core_id 1:\r\n  Iterations:         42\r\n"

	results := Parse(input)
	if len(results) != 1 {
		t.Fatalf("expected 1 PMD, got %d", len(results))
	}
	if results[0].Stats["Iterations"] != 42 {
		t.Errorf("expected Iterations 42, got %d", results[0].Stats["Iterations"])
	}
}

func TestParseNoStatsBlock(t *testing.T) {
	input := `pmd thread numa_id 0 core_id 5:
pmd thread numa_id 1 core_id 6:
  Iterations:         10`

	results := Parse(input)
	if len(results) != 2 {
		t.Fatalf("expected 2 PMDs, got %d", len(results))
	}
	if len(results[0].Stats) != 0 {
		t.Errorf("first PMD: expected 0 stats, got %d", len(results[0].Stats))
	}
	if results[1].Stats["Iterations"] != 10 {
		t.Errorf("second PMD: expected Iterations 10, got %d", results[1].Stats["Iterations"])
	}
}

func TestParseConcurrency(t *testing.T) {
	input := `pmd thread numa_id 0 core_id 1:
  Iterations:         100
  Rx packets:         200`

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results := Parse(input)
			if len(results) != 1 {
				t.Errorf("expected 1 PMD, got %d", len(results))
			}
		}()
	}
	wg.Wait()
}
