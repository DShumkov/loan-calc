// Command server runs the LoanCalculator gRPC service.
//
// Configuration via env:
//
//	GRPC_ADDR     listen address for gRPC (default ":50051")
//	HTTP_ADDR     listen address for health probes (default ":8080")
//	POSTGRES_DSN  required Postgres 18 connection string
//	LOG_LEVEL     debug|info|warn|error (default info)
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	loanv1 "github.com/dshumkov/calc/internal/genproto/loan/v1"
	"github.com/dshumkov/calc/internal/server"
	"github.com/dshumkov/calc/internal/store"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

func main() {
	logger := newLogger(os.Getenv("LOG_LEVEL"))
	slog.SetDefault(logger)

	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	grpcAddr := envOr("GRPC_ADDR", ":50051")
	httpAddr := envOr("HTTP_ADDR", ":8080")
	dsn := os.Getenv("POSTGRES_DSN")
	if dsn == "" {
		return errors.New("POSTGRES_DSN is required")
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(rootCtx, 15*time.Second)
	defer cancel()
	pool, err := store.Connect(connectCtx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	slog.Info("postgres connected")

	// gRPC
	grpcSrv := grpc.NewServer()
	loanv1.RegisterLoanCalculatorServer(grpcSrv, server.New(store.New(pool)))

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus("loan.v1.LoanCalculator", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcSrv, healthSrv)
	reflection.Register(grpcSrv)

	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		return err
	}
	grpcErrCh := make(chan error, 1)
	go func() {
		slog.Info("gRPC listening", "addr", grpcAddr)
		grpcErrCh <- grpcSrv.Serve(lis)
	}()

	// HTTP health probes (k8s liveness/readiness fallback for clusters
	// without native gRPC probe).
	var ready atomic.Bool
	ready.Store(true)
	httpMux := http.NewServeMux()
	httpMux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	httpMux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			http.Error(w, "draining", http.StatusServiceUnavailable)
			return
		}
		pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(pingCtx); err != nil {
			http.Error(w, "db: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	httpSrv := &http.Server{
		Addr:              httpAddr,
		Handler:           httpMux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	httpErrCh := make(chan error, 1)
	go func() {
		slog.Info("HTTP listening", "addr", httpAddr)
		httpErrCh <- httpSrv.ListenAndServe()
	}()

	select {
	case <-rootCtx.Done():
		slog.Info("shutdown signal received")
	case err := <-grpcErrCh:
		return err
	case err := <-httpErrCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	// Graceful shutdown: mark not-ready first so load balancers stop
	// sending traffic, then drain gRPC, then close HTTP, then pool.
	ready.Store(false)
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	healthSrv.SetServingStatus("loan.v1.LoanCalculator", healthpb.HealthCheckResponse_NOT_SERVING)

	stopped := make(chan struct{})
	go func() {
		grpcSrv.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		slog.Warn("graceful gRPC stop timed out; forcing")
		grpcSrv.Stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)

	slog.Info("shutdown complete")
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
