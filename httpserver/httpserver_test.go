// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/internal/configtext/configtexttest"
)

// safetyNet bounds a select that should resolve almost instantly. A bug
// turns a hang into a timeout instead.
const safetyNet = 10 * time.Second

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// memListener is a net.Listener backed by net.Pipe pairs instead of a real
// socket, so the tests need no bound port and run inside a sandbox that may
// not allow one.
type memListener struct {
	pending chan net.Conn
	closed  chan struct{}
	once    sync.Once
}

func newMemListener() *memListener {
	return &memListener{pending: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *memListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.pending:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *memListener) Addr() net.Addr { return fakeAddr{} }

// isClosed reports whether Close has already run, without blocking.
func (l *memListener) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

// dial creates one pipe pair, hands the server end to a pending Accept and
// returns the client end to the caller.
func (l *memListener) dial(ctx context.Context) (net.Conn, error) {
	serverSide, clientSide := net.Pipe()
	select {
	case l.pending <- serverSide:
		return clientSide, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type fakeAddr struct{}

func (fakeAddr) Network() string { return "memory" }
func (fakeAddr) String() string  { return "memory" }

// httpClientFor builds a client that dials through the listener's pipes,
// with keep-alives disabled so a finished request leaves no idle connection
// for a shutdown to wait on.
func httpClientFor(l *memListener) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return l.dial(ctx) },
			DisableKeepAlives: true,
		},
	}
}

func getBody(t *testing.T, c *http.Client, path string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://memory"+path, nil)
	if err != nil {
		t.Fatalf("new request %s: %v", path, err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(body)
}

func TestRunRejectsAnEmptyConfig(t *testing.T) {
	t.Parallel()

	err := Run(context.Background(), Config{})
	if err == nil {
		t.Fatal("Run accepted an empty config")
	}
	for _, want := range []string{"addr", "handler", "logger"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestServeRejectsAnEmptyConfigWithoutDemandingAnAddr(t *testing.T) {
	t.Parallel()

	listener := newMemListener()
	defer func() { _ = listener.Close() }()

	err := Serve(context.Background(), Config{}, listener)
	if err == nil {
		t.Fatal("Serve accepted an empty config")
	}
	for _, want := range []string{"handler", "logger"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "addr") {
		t.Errorf("error %q demands an addr, which a listener makes unnecessary", err)
	}
}

// A listen address is configuration and may hold anything an operator
// pasted, so a failed listen names the field and never the address. Run
// fails these before binding: the address does not parse or does not
// resolve, so no socket is opened.
func TestRunKeepsTheAddressOutOfTheError(t *testing.T) {
	t.Parallel()

	for _, addr := range []string{
		"s3cr3tTOKEN",
		"127.0.0.1:s3cr3tTOKEN",
		"user:s3cr3tTOKEN@127.0.0.1:8080",
	} {
		t.Run(addr, func(t *testing.T) {
			t.Parallel()
			err := Run(context.Background(), Config{
				Addr:    addr,
				Logger:  discardLogger(),
				Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
			})
			configtexttest.AssertHidden(t, err, "s3cr3tTOKEN", "Config.Addr")
		})
	}

	t.Run("metrics", func(t *testing.T) {
		t.Parallel()
		listen := func(_ context.Context, addr string) (net.Listener, error) {
			if addr == "primary.invalid:0" {
				return newMemListener(), nil
			}
			return nil, &net.OpError{Op: "listen", Net: "tcp", Err: &net.AddrError{Err: "missing port in address", Addr: addr}}
		}
		err := runMetrics(context.Background(), Config{
			Addr:    "primary.invalid:0",
			Logger:  discardLogger(),
			Handler: echoHandler("primary"),
		}, MetricsConfig{Addr: "s3cr3tTOKEN", Handler: echoHandler("metrics")}, listen)
		configtexttest.AssertHidden(t, err, "s3cr3tTOKEN", "MetricsConfig.Addr")
	})

	t.Run("a host that does not resolve", func(t *testing.T) {
		t.Parallel()
		listen := func(_ context.Context, addr string) (net.Listener, error) {
			if addr == "primary.invalid:0" {
				return newMemListener(), nil
			}
			return nil, &net.OpError{Op: "listen", Net: "tcp", Err: &net.DNSError{
				Err: "no such host", Name: "s3cr3tTOKEN.invalid", IsNotFound: true,
			}}
		}
		err := runMetrics(context.Background(), Config{
			Addr:    "primary.invalid:0",
			Logger:  discardLogger(),
			Handler: echoHandler("primary"),
		}, MetricsConfig{Addr: "s3cr3tTOKEN.invalid:8080", Handler: echoHandler("metrics")}, listen)
		configtexttest.AssertHidden(t, err, "s3cr3tTOKEN", "listen on MetricsConfig.Addr: the host does not resolve")
	})
}

func TestRunWrapsAListenFailure(t *testing.T) {
	t.Parallel()

	err := Run(context.Background(), Config{
		Addr:    "127.0.0.1:99999",
		Logger:  discardLogger(),
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	})
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Errorf("Run = %v, want a wrapped listen error", err)
	}
}

func TestServeAnswersARequestAndShutsDownCleanly(t *testing.T) {
	t.Parallel()

	listener := newMemListener()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	beforeShutdownCalled := make(chan struct{})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Config{
			Logger: discardLogger(),
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("hello"))
			}),
			DrainDelay:     10 * time.Millisecond,
			BeforeShutdown: func() { close(beforeShutdownCalled) },
		}, listener)
	}()

	if body := getBody(t, httpClientFor(listener), "/"); body != "hello" {
		t.Errorf("body = %q, want %q", body, "hello")
	}

	stop()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Errorf("Serve = %v, want nil for a clean shutdown", err)
		}
	case <-time.After(safetyNet):
		t.Fatal("Serve did not return after the context was cancelled")
	}

	select {
	case <-beforeShutdownCalled:
	default:
		t.Error("BeforeShutdown was never called")
	}
}

func TestServeLetsARequestInFlightFinish(t *testing.T) {
	t.Parallel()

	listener := newMemListener()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	requestStarted := make(chan struct{})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Config{
			Logger: discardLogger(),
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/slow" {
					return
				}
				close(requestStarted)
				// Longer than the drain delay below, so a correct shutdown
				// has to wait for this handler instead of cutting it off.
				time.Sleep(150 * time.Millisecond)
				_, _ = w.Write([]byte("finished"))
			}),
			DrainDelay: 10 * time.Millisecond,
		}, listener)
	}()

	client := httpClientFor(listener)
	answer := make(chan string, 1)
	go func() { answer <- getBody(t, client, "/slow") }()

	<-requestStarted
	stop()

	select {
	case body := <-answer:
		if body != "finished" {
			t.Errorf("body = %q, want the handler's full answer", body)
		}
	case <-time.After(safetyNet):
		t.Fatal("the request in flight was never answered")
	}

	if err := <-serveDone; err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
}

func TestServeSurfacesAListenerFailure(t *testing.T) {
	t.Parallel()

	listener := newMemListener()
	if err := listener.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	err := Serve(context.Background(), Config{
		Logger:  discardLogger(),
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	}, listener)
	if err == nil {
		t.Fatal("Serve returned nil for an already closed listener")
	}
	if errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve = %v, want the real listener error, not ErrServerClosed", err)
	}
}

func TestConfigDefaults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  Config
		want time.Duration
		get  func(Config) time.Duration
	}{
		{"read header timeout", Config{}, DefaultReadHeaderTimeout, func(c Config) time.Duration { return c.ReadHeaderTimeout }},
		{"read timeout", Config{}, DefaultReadTimeout, func(c Config) time.Duration { return c.ReadTimeout }},
		{"write timeout", Config{}, DefaultWriteTimeout, func(c Config) time.Duration { return c.WriteTimeout }},
		{"idle timeout", Config{}, DefaultIdleTimeout, func(c Config) time.Duration { return c.IdleTimeout }},
		{"shutdown timeout", Config{}, DefaultShutdownTimeout, func(c Config) time.Duration { return c.ShutdownTimeout }},
		{"drain delay", Config{}, DefaultDrainDelay, func(c Config) time.Duration { return c.DrainDelay }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := tt.cfg
			cfg.applyDefaults()
			if got := tt.get(cfg); got != tt.want {
				t.Errorf("default = %s, want %s", got, tt.want)
			}
		})
	}

	t.Run("max header bytes", func(t *testing.T) {
		t.Parallel()
		cfg := Config{}
		cfg.applyDefaults()
		if cfg.MaxHeaderBytes != DefaultMaxHeaderBytes {
			t.Errorf("MaxHeaderBytes = %d, want %d", cfg.MaxHeaderBytes, DefaultMaxHeaderBytes)
		}
	})

	t.Run("an explicit value is left alone", func(t *testing.T) {
		t.Parallel()
		cfg := Config{ReadTimeout: time.Second}
		cfg.applyDefaults()
		if cfg.ReadTimeout != time.Second {
			t.Errorf("ReadTimeout = %s, want the configured value unchanged", cfg.ReadTimeout)
		}
	})
}

// echoHandler answers every request with its own name in the body, so a
// test can tell which of the two listeners actually served a response.
func echoHandler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(name))
	})
}

func TestRunMetricsWithNoMetricsAddrBehavesLikeRun(t *testing.T) {
	t.Parallel()

	// Both calls fail at Config validation, with no network touched at all,
	// which is what lets this test run in a sandbox with no socket: the
	// comparison is only meaningful because neither side ever reaches
	// net.Listen.
	runErr := Run(context.Background(), Config{})
	runMetricsErr := RunMetrics(context.Background(), Config{}, MetricsConfig{})

	if runErr == nil || runMetricsErr == nil {
		t.Fatalf("Run = %v, RunMetrics = %v, want both to reject an empty config", runErr, runMetricsErr)
	}
	if runErr.Error() != runMetricsErr.Error() {
		t.Errorf("RunMetrics with no metrics address = %q, want exactly Run's own error %q", runMetricsErr, runErr)
	}
}

func TestRunMetricsWrapsAPrimaryListenFailureWithoutTouchingMetrics(t *testing.T) {
	t.Parallel()

	// 99999 is not a valid port, so this fails at address parsing before any
	// real socket is touched, the same trick TestRunWrapsAListenFailure
	// uses for Run. metrics.Addr is equally invalid, proving it is never
	// reached: RunMetrics fails on the primary address first.
	err := RunMetrics(context.Background(), Config{
		Addr:    "127.0.0.1:99999",
		Logger:  discardLogger(),
		Handler: echoHandler("primary"),
	}, MetricsConfig{
		Addr:    "127.0.0.1:99998",
		Handler: echoHandler("metrics"),
	})
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Errorf("RunMetrics = %v, want a wrapped listen error", err)
	}
	if strings.Contains(err.Error(), "metrics") {
		t.Errorf("RunMetrics = %v, named the metrics listener, which was never reached", err)
	}
}

func TestRunMetricsRejectsAnInvalidMetricsConfigWithoutTouchingTheNetwork(t *testing.T) {
	t.Parallel()

	// metrics.Addr is set but metrics.Handler is not, which RunMetrics has to
	// catch before it ever calls net.Listen for either address: cfg.Addr
	// below is not a real address at all, and would fail if it were ever
	// dialled.
	err := RunMetrics(context.Background(), Config{
		Addr:    "this is not a valid address",
		Logger:  discardLogger(),
		Handler: echoHandler("primary"),
	}, MetricsConfig{
		Addr: "127.0.0.1:99998",
	})
	if err == nil {
		t.Fatal("RunMetrics accepted an metrics config with no handler")
	}
	for _, want := range []string{"metrics", "handler"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestRunMetricsClosesThePrimaryListenerWhenTheMetricsListenFails(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	// The shape of a real failed bind: the address in the *net.OpError, the
	// errno in the *os.SyscallError below it.
	wantErr := &net.OpError{
		Op: "listen", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8081},
		Err: os.NewSyscallError("bind", syscall.EADDRINUSE),
	}

	var calls int
	listen := func(_ context.Context, _ string) (net.Listener, error) {
		calls++
		if calls == 1 {
			return primary, nil
		}
		return nil, wantErr
	}

	err := runMetrics(context.Background(), Config{
		Addr:    "primary.invalid:0",
		Logger:  discardLogger(),
		Handler: echoHandler("primary"),
	}, MetricsConfig{
		Addr:    "metrics.invalid:0",
		Handler: echoHandler("metrics"),
	}, listen)

	if err == nil {
		t.Fatal("runMetrics accepted a listen failure on the metrics address")
	}
	// The errno stays for a caller that matches it, the address does not.
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("runMetrics = %v, want it to wrap EADDRINUSE", err)
	}
	if strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("runMetrics = %v, shows the address", err)
	}
	if !strings.Contains(err.Error(), "metrics") {
		t.Errorf("runMetrics = %v, does not name the metrics listener", err)
	}
	if !primary.isClosed() {
		t.Error("runMetrics left the primary listener open after the metrics listen failed")
	}
}

func TestServeMetricsAnswersOnBothListenersAndShutsDownCleanly(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	metrics := newMemListener()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	var beforeShutdownCalls atomic.Int32
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ServeMetrics(ctx, Config{
			Logger:         discardLogger(),
			Handler:        echoHandler("primary"),
			DrainDelay:     10 * time.Millisecond,
			BeforeShutdown: func() { beforeShutdownCalls.Add(1) },
		}, primary, MetricsConfig{
			Handler: echoHandler("metrics"),
		}, metrics)
	}()

	if body := getBody(t, httpClientFor(primary), "/"); body != "primary" {
		t.Errorf("primary body = %q, want %q", body, "primary")
	}
	if body := getBody(t, httpClientFor(metrics), "/metrics"); body != "metrics" {
		t.Errorf("metrics body = %q, want %q", body, "metrics")
	}

	stop()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Errorf("ServeMetrics = %v, want nil for a clean shutdown", err)
		}
	case <-time.After(safetyNet):
		t.Fatal("ServeMetrics did not return after the context was cancelled")
	}

	if got := beforeShutdownCalls.Load(); got != 1 {
		t.Errorf("BeforeShutdown was called %d times, want exactly 1", got)
	}
}

func TestServeMetricsDefaultsTheMetricsLoggerToThePrimarys(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	metrics := newMemListener()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	serveDone := make(chan error, 1)
	go func() {
		// metrics.Logger is left nil on purpose: Serve would reject that as a
		// missing required field, so a nil Logger reaching the metrics server
		// unchanged would fail this test as soon as it tries to log
		// anything, rather than silently falling back to the primary's.
		serveDone <- ServeMetrics(ctx, Config{
			Logger:     discardLogger(),
			Handler:    echoHandler("primary"),
			DrainDelay: 10 * time.Millisecond,
		}, primary, MetricsConfig{
			Handler: echoHandler("metrics"),
		}, metrics)
	}()

	if body := getBody(t, httpClientFor(metrics), "/metrics"); body != "metrics" {
		t.Errorf("metrics body = %q, want %q", body, "metrics")
	}

	stop()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Errorf("ServeMetrics = %v, want nil", err)
		}
	case <-time.After(safetyNet):
		t.Fatal("ServeMetrics did not return after the context was cancelled")
	}
}

func TestServeMetricsRejectsAnInvalidMetricsConfig(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	defer func() { _ = primary.Close() }()
	metrics := newMemListener()
	defer func() { _ = metrics.Close() }()

	err := ServeMetrics(context.Background(), Config{
		Logger:  discardLogger(),
		Handler: echoHandler("primary"),
	}, primary, MetricsConfig{}, metrics)
	if err == nil {
		t.Fatal("ServeMetrics accepted an metrics config with no handler")
	}
	for _, want := range []string{"metrics", "handler"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestServeMetricsSurfacesAPrimaryFailureAndStopsMetrics(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	if err := primary.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	metrics := newMemListener()
	defer func() { _ = metrics.Close() }()

	done := make(chan error, 1)
	go func() {
		done <- ServeMetrics(context.Background(), Config{
			Logger:  discardLogger(),
			Handler: echoHandler("primary"),
		}, primary, MetricsConfig{
			Handler: echoHandler("metrics"),
		}, metrics)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ServeMetrics returned nil for an already closed primary listener")
		}
		if errors.Is(err, http.ErrServerClosed) {
			t.Errorf("ServeMetrics = %v, want the real listener error, not ErrServerClosed", err)
		}
	case <-time.After(safetyNet):
		t.Fatal("ServeMetrics did not return once the primary listener failed: the metrics goroutine leaked")
	}
}

func TestServeMetricsSurfacesAnMetricsFailureAndStopsPrimary(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	defer func() { _ = primary.Close() }()
	metrics := newMemListener()
	if err := metrics.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- ServeMetrics(context.Background(), Config{
			Logger:  discardLogger(),
			Handler: echoHandler("primary"),
		}, primary, MetricsConfig{
			Handler: echoHandler("metrics"),
		}, metrics)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ServeMetrics returned nil for an already closed metrics listener")
		}
		if errors.Is(err, http.ErrServerClosed) {
			t.Errorf("ServeMetrics = %v, want the real listener error, not ErrServerClosed", err)
		}
	case <-time.After(safetyNet):
		t.Fatal("ServeMetrics did not return once the metrics listener failed: the primary goroutine leaked")
	}
}

func TestServeMetricsLetsARequestInFlightOnTheMetricsListenerFinish(t *testing.T) {
	t.Parallel()

	primary := newMemListener()
	metrics := newMemListener()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	requestStarted := make(chan struct{})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ServeMetrics(ctx, Config{
			Logger:     discardLogger(),
			Handler:    echoHandler("primary"),
			DrainDelay: 10 * time.Millisecond,
		}, primary, MetricsConfig{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/slow" {
					return
				}
				close(requestStarted)
				// Longer than the drain delay above, so a correct shutdown
				// has to let this metrics-side handler finish rather than
				// cutting it off the moment the primary begins to drain.
				time.Sleep(150 * time.Millisecond)
				_, _ = w.Write([]byte("finished"))
			}),
		}, metrics)
	}()

	client := httpClientFor(metrics)
	answer := make(chan string, 1)
	go func() { answer <- getBody(t, client, "/slow") }()

	<-requestStarted
	stop()

	select {
	case body := <-answer:
		if body != "finished" {
			t.Errorf("body = %q, want the handler's full answer", body)
		}
	case <-time.After(safetyNet):
		t.Fatal("the request in flight on the metrics listener was never answered")
	}

	if err := <-serveDone; err != nil {
		t.Errorf("ServeMetrics = %v, want nil", err)
	}
}

// outlivingHandler answers / immediately, and /slow only after sleeping well
// past the ShutdownTimeout the tests below configure: a request to /slow
// still in flight when shutdown starts is still running once srv.Shutdown's
// own deadline expires, which is what makes Shutdown itself return an error
// instead of the listener merely failing to Serve in the first place.
func outlivingHandler(name string, started chan<- struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(started)
			time.Sleep(200 * time.Millisecond)
		}
		_, _ = w.Write([]byte(name))
	})
}

func TestServeMetricsJoinsErrorsWhenShutdownItselfFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		primarySlow bool
		metricsSlow bool
		wantLabels  []string
	}{
		{"shutdown fails on the primary listener alone", true, false, []string{"primary"}},
		{"shutdown fails on the metrics listener alone", false, true, []string{"metrics"}},
		{"shutdown fails on both listeners", true, true, []string{"primary", "metrics"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			primary := newMemListener()
			metrics := newMemListener()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()

			primaryStarted := make(chan struct{})
			metricsStarted := make(chan struct{})

			serveDone := make(chan error, 1)
			go func() {
				serveDone <- ServeMetrics(ctx, Config{
					Logger:          discardLogger(),
					Handler:         outlivingHandler("primary", primaryStarted),
					DrainDelay:      5 * time.Millisecond,
					ShutdownTimeout: 20 * time.Millisecond,
				}, primary, MetricsConfig{
					Handler: outlivingHandler("metrics", metricsStarted),
				}, metrics)
			}()

			// requestDone collects the slow requests this test starts, so it
			// can wait for both of them to actually finish before it ends,
			// rather than leaving a handler goroutine running past the test.
			var requestDone sync.WaitGroup
			if tt.primarySlow {
				requestDone.Add(1)
				go func() {
					defer requestDone.Done()
					_ = getBody(t, httpClientFor(primary), "/slow")
				}()
				<-primaryStarted
			}
			if tt.metricsSlow {
				requestDone.Add(1)
				go func() {
					defer requestDone.Done()
					_ = getBody(t, httpClientFor(metrics), "/slow")
				}()
				<-metricsStarted
			}

			stop()

			var err error
			select {
			case err = <-serveDone:
			case <-time.After(safetyNet):
				t.Fatal("ServeMetrics did not return once shutdown itself timed out")
			}

			if err == nil {
				t.Fatal("ServeMetrics = nil, want an error naming the listener whose shutdown timed out")
			}
			for _, label := range tt.wantLabels {
				if !strings.Contains(err.Error(), label+":") {
					t.Errorf("error %q does not name %q", err, label)
				}
			}

			joined, ok := err.(interface{ Unwrap() []error }) //nolint:errorlint // asserting the concrete shape errors.Join returns is the point of this check
			if !ok {
				t.Fatalf("error %q is not the result of errors.Join", err)
			}
			if got, want := len(joined.Unwrap()), len(tt.wantLabels); got != want {
				t.Errorf("joined error carries %d causes, want %d: %v", got, want, err)
			}

			done := make(chan struct{})
			go func() {
				requestDone.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(safetyNet):
				t.Fatal("a slow request never finished")
			}
		})
	}
}
