package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/openshift/ovs-pmd-exporter/pkg/collector"
	"github.com/openshift/ovs-pmd-exporter/pkg/ovsclient"
	"github.com/openshift/ovs-pmd-exporter/pkg/perfcollector"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"k8s.io/klog/v2"
)

type readinessChecker interface {
	IsReady() bool
}

func newMux(reg *prometheus.Registry, rc readinessChecker) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if rc.IsReady() {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not ready"})
		}
	})
	return mux
}

func main() {
	listenAddr := flag.String("listen-address", ":9809", "Address to listen on for metrics and health endpoints")
	ovsRunDir := flag.String("ovs-rundir", "/var/run/openvswitch", "OVS runtime directory")
	scrapeInterval := flag.Int("scrape-interval", 60, "Seconds window for pmd-rxq-show -secs parameter")
	procDir := flag.String("proc-dir", "/proc", "Path to procfs (use /host/proc when running in a container)")

	klog.InitFlags(nil)
	flag.Parse()

	klog.Infof("starting ovs-pmd-exporter on %s", *listenAddr)

	client := ovsclient.New(*ovsRunDir, *scrapeInterval)
	pmdCollector := collector.New(client, *procDir)
	perfCol := perfcollector.New(client)

	reg := prometheus.NewRegistry()
	reg.MustRegister(pmdCollector)
	reg.MustRegister(perfCol)

	mux := newMux(reg, pmdCollector)

	srv := &http.Server{
		Addr:              *listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("HTTP server error: %w", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	select {
	case sig := <-sigCh:
		klog.Infof("received signal %v, shutting down", sig)
	case err := <-errCh:
		klog.Errorf("server error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		klog.Errorf("shutdown error: %v", err)
	}
}
