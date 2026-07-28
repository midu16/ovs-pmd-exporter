package parser

import (
	"regexp"
	"strconv"
	"strings"
)

type PMDThread struct {
	NumaID        int
	CoreID        int
	Isolated      bool
	RxQueues      []RxQueue
	Overhead      float64
	OverheadAvail bool
}

type RxQueue struct {
	Port       string
	QueueID    int
	Enabled    bool
	Usage      float64
	UsageAvail bool
}

var (
	pmdThreadRe = regexp.MustCompile(`^pmd thread numa_id (\d+) core_id (\d+):$`)
	isolatedRe  = regexp.MustCompile(`^\s*isolated\s*:\s*(true|false)$`)
	rxqUsageRe  = regexp.MustCompile(`^\s*port:\s*(\S+)\s+queue-id:\s*(\d+)\s+\((enabled|disabled)\)\s+pmd usage:\s*([\d.]+)\s*%$`)
	rxqNoUsageRe = regexp.MustCompile(`^\s*port:\s*(\S+)\s+queue-id:\s*(\d+)\s+\((enabled|disabled)\)\s+pmd usage:\s*NOT AVAIL$`)
	overheadRe  = regexp.MustCompile(`^\s*overhead:\s*([\d.]+)\s*%$`)
)

func Parse(output string) []PMDThread {
	var threads []PMDThread
	var current *PMDThread

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")

		if m := pmdThreadRe.FindStringSubmatch(line); m != nil {
			if current != nil {
				threads = append(threads, *current)
			}
			numaID, _ := strconv.Atoi(m[1])
			coreID, _ := strconv.Atoi(m[2])
			current = &PMDThread{
				NumaID: numaID,
				CoreID: coreID,
			}
			continue
		}

		if current == nil {
			continue
		}

		if m := isolatedRe.FindStringSubmatch(line); m != nil {
			current.Isolated = m[1] == "true"
			continue
		}

		if m := rxqUsageRe.FindStringSubmatch(line); m != nil {
			queueID, _ := strconv.Atoi(m[2])
			usage, _ := strconv.ParseFloat(m[4], 64)
			current.RxQueues = append(current.RxQueues, RxQueue{
				Port:       m[1],
				QueueID:    queueID,
				Enabled:    m[3] == "enabled",
				Usage:      usage,
				UsageAvail: true,
			})
			continue
		}

		if m := rxqNoUsageRe.FindStringSubmatch(line); m != nil {
			queueID, _ := strconv.Atoi(m[2])
			current.RxQueues = append(current.RxQueues, RxQueue{
				Port:       m[1],
				QueueID:    queueID,
				Enabled:    m[3] == "enabled",
				Usage:      0,
				UsageAvail: false,
			})
			continue
		}

		if m := overheadRe.FindStringSubmatch(line); m != nil {
			overhead, _ := strconv.ParseFloat(m[1], 64)
			current.Overhead = overhead
			current.OverheadAvail = true
			continue
		}
	}

	if current != nil {
		threads = append(threads, *current)
	}

	return threads
}
