package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"gridline/platform/internal/httpapi"
	"gridline/platform/internal/kube"
	"gridline/platform/internal/ledger"
	"gridline/platform/internal/scheduler"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: platform migrate|init|bootstrap|serve [-db path]")
	}
	command := os.Args[1]
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	db := f.String("db", "platform.db", "SQLite path")
	addr := f.String("listen", "127.0.0.1:8080", "HTTP address")
	slots := f.Int64("slots", 2, "initial cluster capacity")
	staticDir := f.String("web-dir", "", "compiled Vue directory")
	mode := f.String("executor", "local", "local or kubernetes")
	config := f.String("kubeconfig", "", "kubeconfig path; empty uses in-cluster credentials")
	selector := f.String("workload-node-selector", "", "optional workload node label key=value")
	image := f.String("workload-image", "", "CPU workload image in Kubernetes mode")
	if err := f.Parse(os.Args[2:]); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := ledger.Open(ctx, *db)
	if err != nil {
		return err
	}
	defer s.DB.Close()
	switch command {
	case "migrate":
		return nil
	case "bootstrap":
		var count int
		if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM cluster_capacity").Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		fallthrough
	case "init":
		return s.Bootstrap(ctx, os.Getenv("GRIDLINE_ADMIN_TOKEN"), os.Getenv("GRIDLINE_MEMBER_TOKEN"), *slots)
	case "serve":
		if _, err := s.Snapshot(ctx); err != nil {
			return fmt.Errorf("initialize ledger before serving: %w", err)
		}
		var nodes func(context.Context) ([]kube.Node, error)
		runWorker := scheduler.Run
		switch *mode {
		case "local":
		case "kubernetes":
			runner, e := kube.New(*config, *image)
			if e != nil {
				return e
			}
			if err := runner.SetNodeSelector(*selector); err != nil {
				return err
			}
			nodes = runner.Nodes
			runWorker = runner.Run
		default:
			return fmt.Errorf("unknown executor %q", *mode)
		}
		var incompatible int
		if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM attempts WHERE reserved_at IS NOT NULL AND released_at IS NULL AND executor<>?", *mode).Scan(&incompatible); err != nil {
			return err
		}
		if incompatible > 0 {
			return errors.New("unfinished reservations belong to another executor; resume with the previous mode")
		}
		listener, err := net.Listen("tcp", *addr)
		if err != nil {
			return err
		}
		defer listener.Close()
		wake := make(chan struct{}, 1)
		workerCtx, cancelWorker := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() { defer close(stopped); runWorker(workerCtx, s, wake) }()
		defer func() { cancelWorker(); <-stopped }()
		api := httpapi.WithNodes(s, wake, *mode, nodes)
		var handler http.Handler = api
		if *staticDir != "" {
			mux := http.NewServeMux()
			mux.Handle("/api/", api)
			mux.Handle("/healthz", api)
			mux.Handle("/metrics", api)
			mux.Handle("/", http.FileServer(http.Dir(*staticDir)))
			handler = mux
		}
		h := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second}
		done := make(chan error, 1)
		go func() { done <- h.Serve(listener) }()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return h.Shutdown(shutdown)
		}
	default:
		return errors.New("unknown command")
	}
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
