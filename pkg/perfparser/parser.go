package perfparser

import (
	"regexp"
	"strconv"
	"strings"
)

type PMDPerfStats struct {
	NumaID int
	CoreID int
	Stats  map[string]uint64
}

var (
	pmdThreadRe   = regexp.MustCompile(`^pmd thread numa_id (\d+) core_id (\d+):$`)
	pmdPerfStatRe = regexp.MustCompile(`^\s*([^:]+):\s+(\d+)\s*(.*)$`)
)

func Parse(output string) []PMDPerfStats {
	var results []PMDPerfStats
	var current *PMDPerfStats

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")

		if m := pmdThreadRe.FindStringSubmatch(line); m != nil {
			if current != nil {
				results = append(results, *current)
			}
			numaID, _ := strconv.Atoi(m[1])
			coreID, _ := strconv.Atoi(m[2])
			current = &PMDPerfStats{
				NumaID: numaID,
				CoreID: coreID,
				Stats:  make(map[string]uint64),
			}
			continue
		}

		if current == nil {
			continue
		}

		if m := pmdPerfStatRe.FindStringSubmatch(line); m != nil {
			name := strings.TrimSpace(m[1])
			val, err := strconv.ParseUint(m[2], 10, 64)
			if err != nil {
				continue
			}
			current.Stats[name] = val
		}
	}

	if current != nil {
		results = append(results, *current)
	}

	return results
}
