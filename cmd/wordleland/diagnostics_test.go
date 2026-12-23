package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/bridge"
	"github.com/martinstenrose/wordleland/internal/config"
	"github.com/martinstenrose/wordleland/internal/ingest"
)

// newStatusCLI is newCLI in a directory with a short name. A Unix socket's
// path has to fit in about a hundred bytes, and t.TempDir spells out the
// test's name under a temporary directory that is already long on some
// systems.
func newStatusCLI(t *testing.T) *cli {
	t.Helper()
	dir, err := os.MkdirTemp("", "wl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return newCLIIn(t, dir)
}

// startStatus answers on the test database's socket as a running server
// would, and returns once it can be asked.
func startStatus(t *testing.T, c *cli, supervisor *bridge.Supervisor) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		serveStatus(ctx, statusSocketPath(c.dbPath), supervisor, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := askServer(ctx, statusSocketPath(c.dbPath)); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the status socket never answered")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The bridge's state lives in the server's memory, so with no server there
// is nothing to read it from. That has to be said as itself — and fail, for
// a script — rather than print a bridge that looks idle.
func TestDiagnosticsSaysWhenNoServerAnswers(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)

	out, err := c.run("", "diagnostics")
	if err == nil {
		t.Fatalf("diagnostics with no server running succeeded:\n%s", out)
	}
	if !strings.Contains(err.Error(), statusSocketName) {
		t.Errorf("error %q does not name the socket it tried", err)
	}
	// What the database knows is still worth having.
	for _, want := range []string{"Last result", "never", "not answering"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

// No bridge is a deployment choice, not a fault.
func TestDiagnosticsWithoutABridge(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)
	startStatus(t, c, nil)

	out := c.mustRun("", "diagnostics")
	for _, want := range []string{"Server", "running", "Signal bridge", "not configured"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

// The rows the page shows of a bridge, from the one the server is running:
// what it watches, and that nothing has confirmed it yet. A bridge still
// connecting is not a failure.
func TestDiagnosticsReportsTheRunningBridge(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)

	b, err := bridge.New(config.Bridge{
		SignalAPIURL:  "http://127.0.0.1:1",
		SignalAccount: "+46700000000",
		SignalGroupID: "c2FtcGxlLWdyb3VwLWlk",
	}, nil, func(context.Context, ingest.Submission) (ingest.Result, error) {
		return ingest.Result{}, nil
	}, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	startStatus(t, c, bridge.Supervise(b, slog.New(slog.NewTextHandler(io.Discard, nil))))

	out := c.mustRun("", "diagnostics")
	for _, want := range []string{
		"reconnecting",
		"+46700000000",
		"c2FtcGxlLWdyb3VwLWlk",
		"not confirmed yet",
		"nothing since the server started",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

// The answer carries the bot's number. Only whoever can read the database
// beside it may ask.
func TestStatusSocketIsPrivate(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)
	startStatus(t, c, nil)

	info, err := os.Stat(statusSocketPath(c.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("socket mode = %o, want 600", perm)
	}
}

// A server that died leaves its socket behind. The next one has to take the
// path over rather than refuse to listen.
func TestStatusSocketReplacesAStaleOne(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)
	if err := os.WriteFile(statusSocketPath(c.dbPath), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	startStatus(t, c, nil)
	c.mustRun("", "diagnostics")
}

// A second server on the same database must not take the first one's
// socket, and must not remove it on its own way out.
func TestStatusSocketIsNotTakenFromARunningServer(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)
	startStatus(t, c, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveStatus(ctx, statusSocketPath(c.dbPath), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	// It returns by itself, having found the socket answered.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a second server kept running on an answered socket")
	}
	cancel()

	c.mustRun("", "diagnostics")
}
