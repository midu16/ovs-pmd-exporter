package appctl

import (
	"fmt"
	"io"
	"net"
	"net/rpc"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Dialer func(network, address string) (net.Conn, error)

var DefaultDialer Dialer = net.Dial

func getPidFromFile(pidfile string) (int, error) {
	f, err := os.Open(pidfile)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()

	buf, err := io.ReadAll(f)
	if err != nil {
		return 0, err
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(buf)))
	if err != nil {
		return 0, err
	}

	return pid, nil
}

func getPidFromCtlFiles(runDir string) (int, error) {
	pattern := "ovs-vswitchd.*.ctl"
	matches, err := filepath.Glob(filepath.Join(runDir, pattern))
	if err != nil {
		return 0, err
	}

	if len(matches) == 0 {
		return 0, fmt.Errorf("no control socket files found for ovs-vswitchd in %s", runDir)
	}

	re := regexp.MustCompile(`ovs-vswitchd\.(\d+)\.ctl$`)
	for _, match := range matches {
		basename := filepath.Base(match)
		submatch := re.FindStringSubmatch(basename)
		if len(submatch) == 2 {
			pid, err := strconv.Atoi(submatch[1])
			if err == nil {
				return pid, nil
			}
		}
	}

	return 0, fmt.Errorf("could not extract PID from control socket files in %s", runDir)
}

func GetVswitchdPID(runDir string) (int, error) {
	pidfile := filepath.Join(runDir, "ovs-vswitchd.pid")
	pid, err := getPidFromFile(pidfile)
	if err != nil {
		pid, err = getPidFromCtlFiles(runDir)
		if err != nil {
			return 0, fmt.Errorf("failed to get ovs-vswitchd PID: %w", err)
		}
	}
	return pid, nil
}

func Call(runDir, method string, dialer Dialer, args ...string) (string, error) {
	pid, err := GetVswitchdPID(runDir)
	if err != nil {
		return "", err
	}

	sockpath := filepath.Join(runDir, fmt.Sprintf("ovs-vswitchd.%d.ctl", pid))

	if dialer == nil {
		dialer = DefaultDialer
	}

	conn, err := dialer("unix", sockpath)
	if err != nil {
		return "", fmt.Errorf("dial %s: %w", sockpath, err)
	}

	client := rpc.NewClientWithCodec(NewClientCodec(conn))
	defer func() { _ = client.Close() }()

	if args == nil {
		args = make([]string, 0)
	}

	var reply string
	if err = client.Call(method, args, &reply); err != nil {
		return "", fmt.Errorf("rpc call %s: %w", method, err)
	}

	return reply, nil
}
