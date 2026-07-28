package ovsclient

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"k8s.io/klog/v2"
)

const (
	DatapathKernel = "system"
	DatapathNetdev = "netdev"
)

type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (e *execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

type Client struct {
	runDir        string
	scrapeSeconds int
	runner        CommandRunner

	mu            sync.RWMutex
	datapathType  string
	lastTypeCheck time.Time
}

func New(runDir string, scrapeSeconds int) *Client {
	return &Client{
		runDir:        runDir,
		scrapeSeconds: scrapeSeconds,
		runner:        &execRunner{},
	}
}

func NewWithRunner(runDir string, scrapeSeconds int, runner CommandRunner) *Client {
	return &Client{
		runDir:        runDir,
		scrapeSeconds: scrapeSeconds,
		runner:        runner,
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := c.runOVSVsctl(ctx, "get", "bridge", "br-int", "datapath_type")
	if err != nil {
		return "", fmt.Errorf("failed to get datapath type: %w", err)
	}

	dt := strings.TrimSpace(out)
	dt = strings.Trim(dt, "\"")
	if dt == "" {
		dt = DatapathKernel
	}

	c.mu.Lock()
	c.datapathType = dt
	c.lastTypeCheck = time.Now()
	c.mu.Unlock()

	klog.V(2).Infof("OVS datapath type: %s", dt)
	return dt, nil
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	args := []string{"dpif-netdev/pmd-rxq-show"}
	if c.scrapeSeconds > 0 {
		args = append(args, fmt.Sprintf("-secs %d", c.scrapeSeconds))
	}

	out, err := c.runOVSAppCtl(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("pmd-rxq-show failed: %w", err)
	}

	return out, nil
}

func (c *Client) runOVSAppCtl(ctx context.Context, args ...string) (string, error) {
	return c.runCommand(ctx, "ovs-appctl", args...)
}

func (c *Client) runOVSVsctl(ctx context.Context, args ...string) (string, error) {
	return c.runCommand(ctx, "ovs-vsctl", args...)
}

func (c *Client) runCommand(ctx context.Context, name string, args ...string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		out, err := c.runner.Run(ctx, name, args...)
		if err == nil {
			return string(out), nil
		}

		lastErr = fmt.Errorf("%s %v: %w (output: %s)", name, args, err, strings.TrimSpace(string(out)))

		if !strings.Contains(string(out), "Connection refused") {
			return "", lastErr
		}

		klog.V(2).Infof("retrying %s (attempt %d/3): connection refused", name, attempt+1)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
	return "", lastErr
}
