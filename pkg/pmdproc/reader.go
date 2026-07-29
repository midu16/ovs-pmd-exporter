package pmdproc

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type PMDThreadStat struct {
	CoreID            uint64
	CtxSwitches       uint64
	NonVolCtxSwitches uint64
}

var errNotPMD = errors.New("not a pmd thread")

func parseStatus(path string) (PMDThreadStat, error) {
	var stat PMDThreadStat
	f, err := os.Open(path)
	if err != nil {
		return stat, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		tokens := strings.Fields(scanner.Text())
		if len(tokens) != 2 {
			continue
		}
		name, value := tokens[0], tokens[1]

		switch name {
		case "Name:":
			if !strings.HasPrefix(value, "pmd-c") {
				return stat, errNotPMD
			}
		case "Cpus_allowed_list:":
			stat.CoreID, _ = strconv.ParseUint(value, 10, 64)
		case "voluntary_ctxt_switches:":
			stat.CtxSwitches, _ = strconv.ParseUint(value, 10, 64)
		case "nonvoluntary_ctxt_switches:":
			stat.NonVolCtxSwitches, _ = strconv.ParseUint(value, 10, 64)
		}
	}
	if scanner.Err() != nil {
		return stat, scanner.Err()
	}

	return stat, nil
}

func ReadPMDStats(procDir string, vswitchdPID int) (map[uint64]PMDThreadStat, error) {
	tasks := filepath.Join(procDir, strconv.Itoa(vswitchdPID), "task")
	entries, err := os.ReadDir(tasks)
	if err != nil {
		return nil, fmt.Errorf("readdir %s: %w", tasks, err)
	}

	stats := make(map[uint64]PMDThreadStat)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		stat, err := parseStatus(filepath.Join(tasks, e.Name(), "status"))
		if err != nil {
			if errors.Is(err, errNotPMD) {
				continue
			}
			continue
		}
		stats[stat.CoreID] = stat
	}

	return stats, nil
}
