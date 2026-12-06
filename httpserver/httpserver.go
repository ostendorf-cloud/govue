// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package httpserver runs an [http.Server] with explicit timeouts and a
// graceful shutdown sequence.
//
// Every timeout is set explicitly, because the zero value means none: a
// single slow or idle client would otherwise hold a connection, and the
// handler goroutine serving it, open forever.
//
// RunMetrics and ServeMetrics run a second listener, the metrics port,
// alongside the first, for traffic that must never share the application's
// own Ingress route: metrics for a scraper, and anything else reached directly
// inside the cluster rather than from outside it. The two listeners are
// stopped by one cancelled context and drained together. See [MetricsConfig]
// for what belongs there, and docs/concepts/govue.md for the reasoning.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"
)

// Defaults applied by Config.applyDefaults to any zero-value field. An app
// that needs a different value sets the field explicitly.
const (
	DefaultReadHeaderTimeout = 5 * time.Second
	DefaultReadTimeout       = 15 * time.Second
	DefaultWriteTimeout      = 30 * time.Second
	DefaultIdleTimeout       = 60 * time.Second
	DefaultMaxHeaderBytes    = 64 << 10
	// DefaultDrainDelay is the gap between running BeforeShutdown and closing
	// the listener, so a load balancer has time to notice a failing readiness
	// check and stop sending new requests before they are refused. ServeMetrics
	// waits it once, for both listeners together.
	DefaultDrainDelay = 2 * time.Second
	// DefaultShutdownTimeout bounds how long requests already in flight may
	// take to finish once shutdown starts, drain delay not included.
	DefaultShutdownTimeout = 20 * time.Second
)

// Config describes the server to run. Handler and Logger are always
// required. Addr is required only for Run and RunMetrics; a caller using
// Serve or ServeMetrics already has a listener. Every other field has a
// default applied when left at its zero value.
type Config struct {
	Addr    string
	Handler http.Handler
	Logger  *slog.Logger

	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int

	// ShutdownTimeout bounds the call to http.Server.Shutdown.
	ShutdownTimeout time.Duration
	// DrainDelay is waited after BeforeShutdown runs and before the server
	// stops accepting new connections.
	DrainDelay time.Duration
	// BeforeShutdown, when non-nil, runs once before the drain delay starts.
	// It gives the caller a place to fail its own readiness check.
	BeforeShutdown func()
}

// applyDefaults fills every zero-value field with its documented default.
func (c *Config) applyDefaults() {
	if c.ReadHeaderTimeout == 0 {
		c.ReadHeaderTimeout = DefaultReadHeaderTimeout
	}
	if c.ReadTimeout == 0 {
		c.ReadTimeout = DefaultReadTimeout
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = DefaultWriteTimeout
	}
	if c.IdleTimeout == 0 {
		c.IdleTimeout = DefaultIdleTimeout
	}
	if c.MaxHeaderBytes == 0 {
		c.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if c.ShutdownTimeout == 0 {
		c.ShutdownTimeout = DefaultShutdownTimeout
	}
	if c.DrainDelay == 0 {
		c.DrainDelay = DefaultDrainDelay
	}
}

// validate reports every missing required field at once. needAddr is false
// for Serve and ServeMetrics, which take a listener instead of an address.
func (c Config) validate(needAddr bool) error {
	var problems []error
	if needAddr && c.Addr == "" {
		problems = append(problems, errors.New("addr is required"))
	}
	if c.Handler == nil {
		problems = append(problems, errors.New("handler is required"))
	}
	if c.Logger == nil {
		problems = append(problems, errors.New("logger is required"))
	}
	return errors.Join(problems...)
}

// Run opens a TCP listener on cfg.Addr and serves on it until ctx is
// cancelled. It is the entry point for an app that does not already have a
// listener and wants exactly one; Serve is for one that already has a
// listener, and RunMetrics is for one that also wants a second listener, the
// metrics port.
func Run(ctx context.Context, cfg Config) error {
	cfg.applyDefaults()
	if err := cfg.validate(true); err != nil {
		return fmt.Errorf("http server: %w", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("http server: %w", listenFailure("Config.Addr", err))
	}
	return Serve(ctx, cfg, listener)
}

// listenFailure names the field whose address could not be listened on and
// never the address: the *net.OpError of a failed listen quotes it, and so do
// the *net.AddrError and *net.DNSError inside it, while an address is a value
// from the configuration that may hold anything an operator pasted. The
// *os.SyscallError of a failed bind or listen carries the errno only, such as
// EADDRINUSE, so it stays wrapped for a caller that matches it.
func listenFailure(field string, err error) error {
	var (
		sys *os.SyscallError
		dns *net.DNSError
	)
	switch {
	case errors.As(err, &sys):
		return fmt.Errorf("listen on %s (the address is not shown): %w", field, sys)
	case errors.As(err, &dns):
		return fmt.Errorf("listen on %s: the host does not resolve (the address is not shown)", field)
	default:
		return fmt.Errorf("listen on %s: the address must be host:port with a numeric port, such as :8080 "+
			"(the address and the cause are not shown)", field)
	}
}

// Serve runs an HTTP server on listener until ctx is cancelled, then shuts it
// down: run BeforeShutdown, wait the drain delay, stop accepting new
// connections and let requests already in flight finish within
// ShutdownTimeout. It returns nil for a clean shutdown; a shutdown that ran
// out of time, or a serve failure, is returned as an error.
func Serve(ctx context.Context, cfg Config, listener net.Listener) error {
	cfg.applyDefaults()
	if err := cfg.validate(false); err != nil {
		return fmt.Errorf("http server: %w", err)
	}

	srv := buildServer(ctx, cfg)
	serveErr := runServer(cfg.Logger, srv, listener)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	if cfg.BeforeShutdown != nil {
		cfg.BeforeShutdown()
	}
	cfg.Logger.Info("shutting down", "drain_delay", cfg.DrainDelay.String())
	select {
	case <-time.After(cfg.DrainDelay):
	case err := <-serveErr:
		return err
	}

	return shutdownServer(ctx, cfg.Logger, cfg.ShutdownTimeout, listener.Addr().String(), srv, serveErr)
}

// MetricsConfig describes the second listener, the metrics port, RunMetrics and
// ServeMetrics run alongside the primary one: metrics for a scraper, and
// anything else that must never reach the same listener, and therefore the
// same Ingress, as the application's own traffic. See docs/concepts/govue.md
// for what belongs here and what does not.
//
// Handler is required whenever this is passed to RunMetrics with Addr set, or
// to ServeMetrics at all. Logger defaults to the primary Config's Logger when
// left nil. The per-connection settings below follow Config's own documented
// defaults.
//
// There is deliberately no ShutdownTimeout, DrainDelay or BeforeShutdown
// here: shutdown is driven once, from the primary Config, so the two
// listeners always drain together instead of two independently configured
// steps that could disagree.
type MetricsConfig struct {
	Addr    string
	Handler http.Handler
	Logger  *slog.Logger

	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
}

// toConfig builds the Config ServeMetrics runs the metrics port with: this
// MetricsConfig's own address, handler and per-connection timeouts, falling
// back to primaryLogger when Logger is left nil. Every shutdown-related
// field stays at its zero value here; ServeMetrics fills those from the
// primary Config instead, never from this one.
func (a MetricsConfig) toConfig(primaryLogger *slog.Logger) Config {
	logger := a.Logger
	if logger == nil {
		logger = primaryLogger
	}
	return Config{
		Addr:              a.Addr,
		Handler:           a.Handler,
		Logger:            logger,
		ReadHeaderTimeout: a.ReadHeaderTimeout,
		ReadTimeout:       a.ReadTimeout,
		WriteTimeout:      a.WriteTimeout,
		IdleTimeout:       a.IdleTimeout,
		MaxHeaderBytes:    a.MaxHeaderBytes,
	}
}

// RunMetrics opens a TCP listener on cfg.Addr and, when metrics.Addr is not
// empty, a second one on metrics.Addr, then runs ServeMetrics on both until ctx
// is cancelled.
//
// An empty metrics.Addr runs cfg alone, exactly as Run would, including its
// error behaviour: an application that wants no metrics port needs no
// special case to say so, only to leave MetricsConfig unset.
//
// Both configs are validated before either listener is opened, and the
// primary listener is closed again if opening the metrics one fails, so a
// misconfigured metrics port never leaves the primary one bound with
// nothing serving it.
func RunMetrics(ctx context.Context, cfg Config, metrics MetricsConfig) error {
	return runMetrics(ctx, cfg, metrics, func(ctx context.Context, addr string) (net.Listener, error) {
		return (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	})
}

// listenFunc opens a TCP listener on addr, the shape of
// (*net.ListenConfig).Listen with the network fixed to "tcp". runMetrics takes
// one as a parameter instead of calling net.Listen directly, which is the
// seam a test needs to exercise the metrics port failing to bind after the
// primary already succeeded: AGENTS.md forbids a test that binds a real
// port, and a package level variable standing in for this would be the
// global mutable state go-conventions rules out, so the seam is a parameter,
// not a var.
type listenFunc func(ctx context.Context, addr string) (net.Listener, error)

// runMetrics is RunMetrics's body, with listen taking the place of the two
// net.Listen calls so a fake can make the second one fail without binding a
// real port.
func runMetrics(ctx context.Context, cfg Config, metrics MetricsConfig, listen listenFunc) error {
	if metrics.Addr == "" {
		return Run(ctx, cfg)
	}

	cfg.applyDefaults()
	if err := cfg.validate(true); err != nil {
		return fmt.Errorf("http server: %w", err)
	}
	metricsCfg := metrics.toConfig(cfg.Logger)
	// metricsCfg.ShutdownTimeout and metricsCfg.DrainDelay get defaulted here
	// along with every other field, but ServeMetrics never reads either one:
	// shutdown for both listeners is driven from cfg, the primary Config,
	// alone, by design, see MetricsConfig's own doc comment.
	metricsCfg.applyDefaults()
	if err := metricsCfg.validate(true); err != nil {
		return fmt.Errorf("http server: metrics: %w", err)
	}

	listener, err := listen(ctx, cfg.Addr)
	if err != nil {
		return fmt.Errorf("http server: %w", listenFailure("Config.Addr", err))
	}
	metricsListener, err := listen(ctx, metricsCfg.Addr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("http server: metrics: %w", listenFailure("MetricsConfig.Addr", err))
	}

	return ServeMetrics(ctx, cfg, listener, metrics, metricsListener)
}

// ServeMetrics runs cfg on listener and metrics on metricsListener until ctx is
// cancelled, then shuts both down as one unit: cfg.BeforeShutdown runs
// exactly once, both listeners then wait cfg.DrainDelay concurrently rather
// than one after the other, and both get cfg.ShutdownTimeout to let a
// request already in flight finish, the two budgets running at the same
// time rather than stacking.
//
// A failure on either listener before shutdown starts stops the other
// immediately: its *http.Server is closed and its Serve goroutine is waited
// on before ServeMetrics returns with the one error that actually caused the
// stop, so neither listener, and neither goroutine, is left running because
// its sibling died. A failure once shutdown has started, from either
// listener's own Shutdown call or its Serve goroutine's own exit, is
// reported from both sides through errors.Join instead: by then each
// listener is already stopping on its own terms, so there is no longer a
// healthy sibling to cut short, only two independent results to report
// honestly.
func ServeMetrics(ctx context.Context, cfg Config, listener net.Listener, metrics MetricsConfig, metricsListener net.Listener) error {
	cfg.applyDefaults()
	if err := cfg.validate(false); err != nil {
		return fmt.Errorf("http server: %w", err)
	}
	metricsCfg := metrics.toConfig(cfg.Logger)
	// metricsCfg.ShutdownTimeout and metricsCfg.DrainDelay get defaulted here
	// along with every other field, but are never read below: both
	// shutdownServer calls past this point use cfg.ShutdownTimeout and
	// cfg.DrainDelay, the primary Config's own, for both listeners.
	metricsCfg.applyDefaults()
	if err := metricsCfg.validate(false); err != nil {
		return fmt.Errorf("http server: metrics: %w", err)
	}

	srv := buildServer(ctx, cfg)
	metricsSrv := buildServer(ctx, metricsCfg)

	serveErr := runServer(cfg.Logger, srv, listener)
	metricsServeErr := runServer(metricsCfg.Logger, metricsSrv, metricsListener)

	if err := raceServers(ctx.Done(), srv, metricsSrv, serveErr, metricsServeErr); err != nil {
		return err
	}

	if cfg.BeforeShutdown != nil {
		cfg.BeforeShutdown()
	}
	cfg.Logger.Info("shutting down", "drain_delay", cfg.DrainDelay.String())
	if err := raceServers(afterDelay(cfg.DrainDelay), srv, metricsSrv, serveErr, metricsServeErr); err != nil {
		return err
	}

	type shutdownResult struct {
		label string
		err   error
	}
	results := make(chan shutdownResult, 2)
	go func() {
		err := shutdownServer(ctx, cfg.Logger, cfg.ShutdownTimeout, listener.Addr().String(), srv, serveErr)
		results <- shutdownResult{"primary", err}
	}()
	go func() {
		err := shutdownServer(ctx, metricsCfg.Logger, cfg.ShutdownTimeout, metricsListener.Addr().String(), metricsSrv, metricsServeErr)
		results <- shutdownResult{"metrics", err}
	}()

	var errs []error
	for range 2 {
		if r := <-results; r.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.label, r.err))
		}
	}
	return errors.Join(errs...)
}

// raceServers waits for signal, which fires once ctx is done or once a drain
// delay has elapsed depending on the caller, or returns early the moment
// either server fails. A failure on one side closes the other's server
// immediately and waits for its Serve goroutine to actually return, instead
// of leaving it running, or leaving it to be waited on forever, because its
// sibling died first. It returns nil when signal fired first.
func raceServers(signal <-chan struct{}, primary, metrics *http.Server, primaryErr, metricsErr <-chan error) error {
	select {
	case <-signal:
		return nil
	case err := <-primaryErr:
		_ = metrics.Close()
		drain(metricsErr) // err below is already the real failure
		return err
	case err := <-metricsErr:
		_ = primary.Close()
		drain(primaryErr) // err below is already the real failure
		return err
	}
}

// drain waits for errServed's own Serve goroutine to actually return,
// discarding the result: a sibling forced closed with *http.Server.Close
// above always reports http.ErrServerClosed, which is never the error worth
// reporting once the caller already has the one that caused the stop.
func drain(errServed <-chan error) {
	<-errServed //nolint:errcheck // always http.ErrServerClosed from the Close above, never the error worth reporting
}

// afterDelay returns a channel closed once d has elapsed, the <-chan
// struct{} shape raceServers needs; time.After's own <-chan time.Time
// carries a value raceServers has no use for.
func afterDelay(d time.Duration) <-chan struct{} {
	done := make(chan struct{})
	time.AfterFunc(d, func() { close(done) })
	return done
}

// buildServer constructs the *http.Server Serve and ServeMetrics both run,
// from a cfg that has already had its defaults applied. ctx is the caller's
// own context, used unmodified as the base for every request so a request
// in flight is not cancelled the instant shutdown starts: Shutdown cancels
// it instead, once the drain delay has passed.
func buildServer(ctx context.Context, cfg Config) *http.Server {
	return &http.Server{
		Handler:           cfg.Handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		MaxHeaderBytes:    cfg.MaxHeaderBytes,
		// The server's own error log belongs in the structured log, not on
		// stderr.
		ErrorLog: slog.NewLogLogger(cfg.Logger.Handler(), slog.LevelWarn),
		// Nothing in this package answers a bare OPTIONS *.
		DisableGeneralOptionsHandler: true,
		// A request's context must not be cancelled the instant shutdown
		// starts; it is cancelled instead by Shutdown itself, once the
		// drain delay has passed.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
}

// runServer starts srv serving listener in its own goroutine and returns a
// channel that carries its eventual result exactly once, so a caller can
// select on it without ever blocking on srv.Serve directly.
func runServer(logger *slog.Logger, srv *http.Server, listener net.Listener) <-chan error {
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", listener.Addr().String())
		serveErr <- srv.Serve(listener)
	}()
	return serveErr
}

// shutdownServer stops accepting new connections on srv and lets requests
// already in flight finish within timeout, derived from ctx so the shutdown
// call itself is not cancelled the instant ctx is. addr names the listener
// in the log lines below, which matters once ServeMetrics logs two of them.
func shutdownServer(ctx context.Context, logger *slog.Logger, timeout time.Duration, addr string, srv *http.Server, serveErr <-chan error) error {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http server: shutdown: %w", err)
	}

	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		logger.Warn("did not close cleanly", "addr", addr, "error", err)
		return err
	}
	logger.Info("stopped", "addr", addr)
	return nil
}
