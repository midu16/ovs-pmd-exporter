package parser

import (
	"sync"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []PMDThread
	}{
		{
			name:     "empty output",
			input:    "",
			expected: nil,
		},
		{
			name:     "kernel datapath error",
			input:    "please specify an existing datapath\novs-appctl: ovs-vswitchd: server returned an error",
			expected: nil,
		},
		{
			name: "single PMD with two ports",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdkphy1          queue-id:  0 (enabled)   pmd usage: 70 %
  port: dpdkvhost0        queue-id:  0 (enabled)   pmd usage:  0 %
  overhead: 11 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdkphy1", QueueID: 0, Enabled: true, Usage: 70, UsageAvail: true},
						{Port: "dpdkvhost0", QueueID: 0, Enabled: true, Usage: 0, UsageAvail: true},
					},
					Overhead:      11,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "multiple PMD threads",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdkphy1          queue-id:  0 (enabled)   pmd usage: 70 %
  overhead: 11 %
pmd thread numa_id 0 core_id 6:
  isolated : false
  port: dpdkphy0          queue-id:  0 (enabled)   pmd usage: 64 %
  port: dpdkvhost1        queue-id:  0 (enabled)   pmd usage:  0 %
  overhead:  8 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdkphy1", QueueID: 0, Enabled: true, Usage: 70, UsageAvail: true},
					},
					Overhead:      11,
					OverheadAvail: true,
				},
				{
					NumaID:   0,
					CoreID:   6,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdkphy0", QueueID: 0, Enabled: true, Usage: 64, UsageAvail: true},
						{Port: "dpdkvhost1", QueueID: 0, Enabled: true, Usage: 0, UsageAvail: true},
					},
					Overhead:      8,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "isolated PMD thread",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 1:
  isolated : true
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 55 %
  overhead:  3 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   1,
					Isolated: true,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 55, UsageAvail: true},
					},
					Overhead:      3,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "PMD with no assigned queues",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 1 core_id 3:
  isolated : false
  overhead: NOT AVAIL`,
			expected: []PMDThread{
				{
					NumaID:        1,
					CoreID:        3,
					Isolated:      false,
					RxQueues:      nil,
					Overhead:      0,
					OverheadAvail: false,
				},
			},
		},
		{
			name: "NOT AVAIL usage values",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 2:
  isolated : false
  port: p0                queue-id:  0 (enabled)   pmd usage: NOT AVAIL
  overhead: NOT AVAIL`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   2,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "p0", QueueID: 0, Enabled: true, Usage: 0, UsageAvail: false},
					},
					Overhead:      0,
					OverheadAvail: false,
				},
			},
		},
		{
			name: "disabled queue",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 5:
  isolated : false
  port: dpdk0             queue-id:  1 (disabled)  pmd usage: 10 %
  overhead:  2 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   5,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 1, Enabled: false, Usage: 10, UsageAvail: true},
					},
					Overhead:      2,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "multiple queues per port",
			input: `Displaying last 5 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 30 %
  port: dpdk0             queue-id:  1 (enabled)   pmd usage: 25 %
  port: dpdk0             queue-id:  2 (enabled)   pmd usage: 20 %
  overhead:  5 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 30, UsageAvail: true},
						{Port: "dpdk0", QueueID: 1, Enabled: true, Usage: 25, UsageAvail: true},
						{Port: "dpdk0", QueueID: 2, Enabled: true, Usage: 20, UsageAvail: true},
					},
					Overhead:      5,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "multi-NUMA",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 2:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 40 %
  overhead:  5 %
pmd thread numa_id 1 core_id 10:
  isolated : true
  port: dpdk1             queue-id:  0 (enabled)   pmd usage: 60 %
  overhead:  7 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   2,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 40, UsageAvail: true},
					},
					Overhead:      5,
					OverheadAvail: true,
				},
				{
					NumaID:   1,
					CoreID:   10,
					Isolated: true,
					RxQueues: []RxQueue{
						{Port: "dpdk1", QueueID: 0, Enabled: true, Usage: 60, UsageAvail: true},
					},
					Overhead:      7,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "CRLF line endings",
			input: "Displaying last 60 seconds pmd usage %\r\npmd thread numa_id 0 core_id 4:\r\n  isolated : false\r\n  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 50 %\r\n  overhead: 10 %\r\n",
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 50, UsageAvail: true},
					},
					Overhead:      10,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "fractional usage values",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70.5 %
  overhead: 11.3 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 70.5, UsageAvail: true},
					},
					Overhead:      11.3,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "extra blank lines between sections",
			input: `Displaying last 60 seconds pmd usage %

pmd thread numa_id 0 core_id 4:
  isolated : false

  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 30 %

  overhead: 5 %

pmd thread numa_id 0 core_id 6:
  isolated : false
  port: dpdk1             queue-id:  0 (enabled)   pmd usage: 20 %
  overhead: 3 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 30, UsageAvail: true},
					},
					Overhead:      5,
					OverheadAvail: true,
				},
				{
					NumaID:   0,
					CoreID:   6,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk1", QueueID: 0, Enabled: true, Usage: 20, UsageAvail: true},
					},
					Overhead:      3,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "malformed lines mixed with valid",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  some garbage text that should be ignored
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 40 %
  more nonsense
  overhead: 6 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 40, UsageAvail: true},
					},
					Overhead:      6,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "high queue and NUMA IDs",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 3 core_id 127:
  isolated : false
  port: dpdk0             queue-id: 15 (enabled)   pmd usage: 22 %
  overhead: 1 %`,
			expected: []PMDThread{
				{
					NumaID:   3,
					CoreID:   127,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 15, Enabled: true, Usage: 22, UsageAvail: true},
					},
					Overhead:      1,
					OverheadAvail: true,
				},
			},
		},
		{
			name:     "whitespace-only input",
			input:    "   \n  \n  ",
			expected: nil,
		},
		{
			name: "trailing newlines",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 50 %
  overhead: 10 %


`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 50, UsageAvail: true},
					},
					Overhead:      10,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "zero overhead",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 10 %
  overhead: 0 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 10, UsageAvail: true},
					},
					Overhead:      0,
					OverheadAvail: true,
				},
			},
		},
		{
			name: "mixed enabled and disabled in one PMD",
			input: `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 50 %
  port: dpdk0             queue-id:  1 (disabled)  pmd usage: 0 %
  port: dpdk1             queue-id:  0 (enabled)   pmd usage: 30 %
  overhead: 8 %`,
			expected: []PMDThread{
				{
					NumaID:   0,
					CoreID:   4,
					Isolated: false,
					RxQueues: []RxQueue{
						{Port: "dpdk0", QueueID: 0, Enabled: true, Usage: 50, UsageAvail: true},
						{Port: "dpdk0", QueueID: 1, Enabled: false, Usage: 0, UsageAvail: true},
						{Port: "dpdk1", QueueID: 0, Enabled: true, Usage: 30, UsageAvail: true},
					},
					Overhead:      8,
					OverheadAvail: true,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Parse(tt.input)

			if len(result) != len(tt.expected) {
				t.Fatalf("expected %d threads, got %d", len(tt.expected), len(result))
			}

			for i, exp := range tt.expected {
				got := result[i]
				if got.NumaID != exp.NumaID {
					t.Errorf("thread[%d].NumaID: expected %d, got %d", i, exp.NumaID, got.NumaID)
				}
				if got.CoreID != exp.CoreID {
					t.Errorf("thread[%d].CoreID: expected %d, got %d", i, exp.CoreID, got.CoreID)
				}
				if got.Isolated != exp.Isolated {
					t.Errorf("thread[%d].Isolated: expected %v, got %v", i, exp.Isolated, got.Isolated)
				}
				if got.Overhead != exp.Overhead {
					t.Errorf("thread[%d].Overhead: expected %f, got %f", i, exp.Overhead, got.Overhead)
				}
				if got.OverheadAvail != exp.OverheadAvail {
					t.Errorf("thread[%d].OverheadAvail: expected %v, got %v", i, exp.OverheadAvail, got.OverheadAvail)
				}
				if len(got.RxQueues) != len(exp.RxQueues) {
					t.Fatalf("thread[%d].RxQueues: expected %d, got %d", i, len(exp.RxQueues), len(got.RxQueues))
				}
				for j, eq := range exp.RxQueues {
					gq := got.RxQueues[j]
					if gq.Port != eq.Port {
						t.Errorf("thread[%d].RxQueues[%d].Port: expected %q, got %q", i, j, eq.Port, gq.Port)
					}
					if gq.QueueID != eq.QueueID {
						t.Errorf("thread[%d].RxQueues[%d].QueueID: expected %d, got %d", i, j, eq.QueueID, gq.QueueID)
					}
					if gq.Enabled != eq.Enabled {
						t.Errorf("thread[%d].RxQueues[%d].Enabled: expected %v, got %v", i, j, eq.Enabled, gq.Enabled)
					}
					if gq.Usage != eq.Usage {
						t.Errorf("thread[%d].RxQueues[%d].Usage: expected %f, got %f", i, j, eq.Usage, gq.Usage)
					}
					if gq.UsageAvail != eq.UsageAvail {
						t.Errorf("thread[%d].RxQueues[%d].UsageAvail: expected %v, got %v", i, j, eq.UsageAvail, gq.UsageAvail)
					}
				}
			}
		})
	}
}

func TestParseConcurrency(t *testing.T) {
	input := `Displaying last 60 seconds pmd usage %
pmd thread numa_id 0 core_id 4:
  isolated : false
  port: dpdk0             queue-id:  0 (enabled)   pmd usage: 70 %
  overhead: 11 %`

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := Parse(input)
			if len(result) != 1 {
				t.Errorf("expected 1 thread, got %d", len(result))
			}
		}()
	}
	wg.Wait()
}
