package ovsclient

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/openshift/ovs-pmd-exporter/pkg/appctl"
	"k8s.io/klog/v2"
)

const (
	DatapathKernel = "system"
	DatapathNetdev = "netdev"
)

type AppCtlCaller interface {
	Call(runDir, method string, dialer appctl.Dialer, args ...string) (string, error)
}

type defaultAppCtl struct{}

func (d *defaultAppCtl) Call(runDir, method string, dialer appctl.Dialer, args ...string) (string, error) {
	return appctl.Call(runDir, method, dialer, args...)
}

type Client struct {
	runDir        string
	scrapeSeconds int
	appctl        AppCtlCaller
	dialer        appctl.Dialer

	mu            sync.RWMutex
	datapathType  string
	lastTypeCheck time.Time
}

func New(runDir string, scrapeSeconds int) *Client {
	return &Client{
		runDir:        runDir,
		scrapeSeconds: scrapeSeconds,
		appctl:        &defaultAppCtl{},
		dialer:        net.Dial,
	}
}

func NewWithAppCtl(runDir string, scrapeSeconds int, caller AppCtlCaller) *Client {
	return &Client{
		runDir:        runDir,
		scrapeSeconds: scrapeSeconds,
		appctl:        caller,
	}
}

func (c *Client) GetDatapathType() (string, error) {
	c.mu.RLock()
	if c.datapathType != "" && time.Since(c.lastTypeCheck) < 5*time.Minute {
		dt := c.datapathType
		c.mu.RUnlock()
		return dt, nil
	}
	c.mu.RUnlock()

	out, err := c.callWithRetry("dpif/show")
	if err != nil {
		return "", fmt.Errorf("failed to get datapath type: %w", err)
	}

	dt := parseDatapathType(out)

	c.mu.Lock()
	c.datapathType = dt
	c.lastTypeCheck = time.Now()
	c.mu.Unlock()

	klog.V(2).Infof("OVS datapath type: %s", dt)
	return dt, nil
}

func parseDatapathType(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "@"); idx >= 0 {
			dt := line[:idx]
			if dt == DatapathNetdev || dt == DatapathKernel {
				return dt
			}
		}
	}
	return DatapathKernel
}

func (c *Client) GetPMDRxqShow() (string, error) {
	dt, err := c.GetDatapathType()
	if err != nil {
		return "", err
	}

	if dt != DatapathNetdev {
		klog.V(3).Infof("datapath type is %q, skipping pmd-rxq-show", dt)
		return "", nil
	}

	var args []string
	if c.scrapeSeconds > 0 {
		args = append(args, fmt.Sprintf("-secs %d", c.scrapeSeconds))
	}

	out, err := c.callWithRetry("dpif-netdev/pmd-rxq-show", args...)
	if err != nil {
		return "", fmt.Errorf("pmd-rxq-show failed: %w", err)
	}

	return out, nil
}

func (c *Client) GetPMDPerfShow() (string, error) {
	dt, err := c.GetDatapathType()
	if err != nil {
		return "", err
	}

	if dt != DatapathNetdev {
		klog.V(3).Infof("datapath type is %q, skipping pmd-perf-show", dt)
		return "", nil
	}

	out, err := c.callWithRetry("dpif-netdev/pmd-perf-show")
	if err != nil {
		return "", fmt.Errorf("pmd-perf-show failed: %w", err)
	}

	return out, nil
}

func (c *Client) GetVswitchdPID() (int, error) {
	return appctl.GetVswitchdPID(c.runDir)
}

func (c *Client) callWithRetry(method string, args ...string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		out, err := c.appctl.Call(c.runDir, method, c.dialer, args...)
		if err == nil {
			return out, nil
		}

		lastErr = err

		if !strings.Contains(err.Error(), "connection refused") &&
			!strings.Contains(err.Error(), "no such file") {
			return "", lastErr
		}

		klog.V(2).Infof("retrying %s (attempt %d/3): %v", method, attempt+1, err)
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	return "", lastErr
}
