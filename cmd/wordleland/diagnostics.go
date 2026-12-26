package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/martinstenrose/wordleland/internal/bridge"
	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/version"
)

// The running server answers for itself on a Unix socket beside the
// database, because what Diagnostics shows of the bridge exists only in that
// process's memory: whether it is connected, when a frame last arrived, what
// signal-cli confirmed. Every other verb reads the database and is done.
//
// A socket rather than a route on the HTTP listener, deliberately. The
// answer carries the bot's phone number, and the listener is the thing a
// reverse proxy forwards to; telling a local caller from a proxied one there
// comes down to trusting an address or a header. A file is reachable by
// exactly whoever can already read the database next to it, which is who the
// CLI has always been for.
const statusSocketName = "wordleland.sock"

func statusSocketPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), statusSocketName)
}

// serverStatus is what the running server says about itself.
type serverStatus struct {
	// Version is the server's build, which is not necessarily the build
	// asking: an image pulled but not yet restarted into is the case where
	// they differ.
	Version string
	// Bridge is nil when no Signal bridge is configured.
	Bridge *bridgeStatus
}

type bridgeStatus struct {
	Alive bool
	// Why is the supervisor's reason for having stopped, when it has.
	Why    string
	Status bridge.Status
}

// serveStatus answers on the socket until ctx is cancelled.
//
// Failing to listen is reported and survived: a server that cannot be asked
// how it is doing is still a server, and the page says the same things.
func serveStatus(ctx context.Context, path string, supervisor *bridge.Supervisor, logger *slog.Logger) {
	// A socket file outlives the process that made it, so one that is here
	// is usually from a server that is gone, and is taken over. One that
	// still answers is not: a second serve on the same database — started
	// by mistake, or the old container still stopping beside the new one —
	// would otherwise take a running server's socket from it and leave
	// `diagnostics` saying nothing is running.
	if _, err := askServer(ctx, path); err == nil {
		logger.Warn("another server is answering on the status socket; leaving it alone",
			"path", path)
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("could not clear the old status socket; `wordleland diagnostics` will not reach this server",
			"path", path, "error", err)
		return
	}
	ln, err := listenPrivate(path)
	if err != nil {
		logger.Warn("could not open the status socket; `wordleland diagnostics` will not reach this server",
			"path", path, "error", err)
		return
	}
	// Removed on the way out only while it is still this server's: by then
	// the path may hold the socket of the one that replaced it.
	mine, statErr := os.Stat(path)
	defer func() {
		if now, err := os.Stat(path); statErr == nil && err == nil && os.SameFile(mine, now) {
			os.Remove(path)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		st := serverStatus{Version: version.String()}
		if supervisor != nil {
			alive, why := supervisor.Alive()
			st.Bridge = &bridgeStatus{Alive: alive, Why: why, Status: supervisor.Status()}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Warn("the status socket stopped", "error", err)
	}
}

// listenPrivate opens the socket readable by its owner alone from the moment
// anybody else can reach it. Listening at the path and then restricting it
// leaves it open for the moment in between, and a connection made then is
// served like any other.
//
// So it is made inside a directory only the owner can enter, restricted
// there, and moved into place. Not by narrowing the umask around the
// listen: that is the whole process's, and a directory another goroutine
// creates in the same instant comes out unusable.
func listenPrivate(path string) (*net.UnixListener, error) {
	dir, err := os.MkdirTemp(filepath.Dir(path), ".sock")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	made := filepath.Join(dir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: made, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// The listener would otherwise unlink the path it was made at, which
	// by then is somebody else's or nothing.
	ln.SetUnlinkOnClose(false)
	if err = os.Chmod(made, 0o600); err == nil {
		err = os.Rename(made, path)
	}
	if err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// askServer reads the running server's status from its socket.
func askServer(ctx context.Context, path string) (serverStatus, error) {
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", path)
			},
		},
	}
	defer client.CloseIdleConnections()

	var st serverStatus
	// The host is a placeholder: the dialer above goes to the socket
	// whatever it says.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://wordleland/status", nil)
	if err != nil {
		return st, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, fmt.Errorf("status %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st)
	return st, err
}

// runDiagnostics prints what Admin → Diagnostics shows, for a shell: the
// board's freshness from the database, and the bridge from the running
// server.
//
// It fails when the server does not answer or its bridge has stopped — the
// two states the liveness probe also fails on — and not for anything the
// bridge is already retrying, so a script can lean on the exit code without
// tripping over a reconnect.
func runDiagnostics(e *env, args []string) error {
	fs := flagSet(e, "diagnostics")
	if err := fs.Parse(args); err != nil {
		return err
	}
	now := time.Now()

	fresh, err := store.ReadFreshness(e.ctx, e.db)
	if err != nil {
		return err
	}

	socket := statusSocketPath(e.dbPath)
	st, askErr := askServer(e.ctx, socket)
	if askErr != nil {
		askErr = fmt.Errorf("no running server answered on %s: %w", socket, askErr)
	}

	if e.json {
		if err := e.printJSON(newDiagnosticsRecord(fresh, st, askErr == nil)); err != nil {
			return err
		}
		if askErr != nil {
			return askErr
		}
		return bridgeFailure(st.Bridge)
	}

	// Aligned rather than bordered: it is one thing described, not rows to
	// compare.
	w := tabwriter.NewWriter(e.out, 0, 0, 2, ' ', 0)
	row := func(label, value string) { fmt.Fprintf(w, "%s\t%s\n", label, value) }

	last := "never"
	if !fresh.LastResultAt.IsZero() {
		last = since(fresh.LastResultAt, now)
	}
	row("Last result", last)
	puzzle := "nothing yet"
	if fresh.LatestPuzzle > 0 {
		puzzle = fmt.Sprintf("%d", fresh.LatestPuzzle)
	}
	row("Newest puzzle", puzzle)
	row("Held", fmt.Sprintf("%d result(s) from %d unclaimed sender(s)",
		fresh.PendingResults, fresh.PendingSenders))

	if askErr != nil {
		row("Server", "not answering")
	} else {
		row("Server", "running, "+st.Version)
		bridgeRows(row, st.Bridge, now)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if askErr != nil {
		return askErr
	}
	return bridgeFailure(st.Bridge)
}

// diagnosticsRecord is the report for --json.
type diagnosticsRecord struct {
	LastResultAt *time.Time `json:"last_result_at"`
	NewestPuzzle *int       `json:"newest_puzzle"`
	HeldResults  int        `json:"held_results"`
	HeldSenders  int        `json:"held_senders"`
	// Server is null when none answered, and Bridge when the one that did
	// has none configured.
	Server *serverRecord `json:"server"`
}

type serverRecord struct {
	Version string        `json:"version"`
	Bridge  *bridgeRecord `json:"bridge"`
}

type bridgeRecord struct {
	Running       bool       `json:"running"`
	StoppedReason *string    `json:"stopped_reason"`
	Connected     bool       `json:"connected"`
	Since         *time.Time `json:"since"`
	Account       string     `json:"account"`
	GroupID       string     `json:"group_id"`
	GroupName     *string    `json:"group_name"`
	// Configuration is confirmed, failed, or pending while signal-cli has
	// not answered.
	Configuration        string     `json:"configuration"`
	ConfigurationProblem *string    `json:"configuration_problem"`
	LastMessageAt        *time.Time `json:"last_message_at"`
	ResultsLost          int        `json:"results_lost"`
	DeliveryFailingSince *time.Time `json:"delivery_failing_since"`
	NeedsAttention       *string    `json:"needs_attention"`
}

func newDiagnosticsRecord(fresh store.Freshness, st serverStatus, answered bool) diagnosticsRecord {
	r := diagnosticsRecord{
		LastResultAt: jsonTime(fresh.LastResultAt),
		HeldResults:  fresh.PendingResults,
		HeldSenders:  fresh.PendingSenders,
	}
	if fresh.LatestPuzzle > 0 {
		r.NewestPuzzle = &fresh.LatestPuzzle
	}
	if !answered {
		return r
	}
	r.Server = &serverRecord{Version: st.Version}
	if st.Bridge == nil {
		return r
	}
	b := st.Bridge.Status
	configuration := "pending"
	switch {
	case b.Verification.OK():
		configuration = "confirmed"
	case b.Verification.Done:
		configuration = "failed"
	}
	r.Server.Bridge = &bridgeRecord{
		Running:              st.Bridge.Alive,
		StoppedReason:        orNull(st.Bridge.Why),
		Connected:            b.Connected,
		Since:                jsonTime(b.Since),
		Account:              b.Account,
		GroupID:              b.Group,
		GroupName:            orNull(b.Verification.GroupName),
		Configuration:        configuration,
		ConfigurationProblem: orNull(b.Verification.Problem),
		LastMessageAt:        jsonTime(b.LastMessage),
		ResultsLost:          b.Dropped,
		DeliveryFailingSince: jsonTime(b.DeliveryFailingSince),
	}
	if !b.OK {
		r.Server.Bridge.NeedsAttention = orNull(b.Reason)
	}
	return r
}

// bridgeFailure is the error for a bridge that has stopped.
func bridgeFailure(b *bridgeStatus) error {
	if b == nil || b.Alive {
		return nil
	}
	return errors.New("the Signal bridge has stopped: " + b.Why)
}

// bridgeRows describes the bridge.
func bridgeRows(row func(label, value string), b *bridgeStatus, now time.Time) {
	if b == nil {
		row("Signal bridge", "not configured")
		return
	}
	st := b.Status

	if b.Alive {
		row("Signal bridge", "running")
	} else {
		row("Signal bridge", "stopped: "+b.Why)
	}

	connection := "reconnecting"
	if st.Connected {
		connection = "connected"
	}
	if !st.Since.IsZero() {
		connection += ", since " + since(st.Since, now)
	}
	row("Connection", connection)

	row("Watching account", st.Account)
	group := st.Group
	if name := st.Verification.GroupName; name != "" {
		group += fmt.Sprintf(" (%q)", name)
	}
	row("Watching group", group)

	switch v := st.Verification; {
	case v.OK():
		row("Configuration", "the account is registered, and a member of this group; checked "+since(v.At, now))
	case v.Done:
		row("Configuration", "cannot work: "+v.Problem)
	default:
		row("Configuration", "not confirmed yet; signal-cli has not answered")
	}

	// Any frame counts, not only results, and the count starts empty at
	// every restart: see the same row on the page.
	seen := "nothing since the server started"
	if !st.LastMessage.IsZero() {
		seen = since(st.LastMessage, now)
	}
	row("Last message seen", seen)

	if st.Dropped > 0 {
		row("Results lost", fmt.Sprintf("%d; nothing will redeliver them, enter them with `results set`", st.Dropped))
	}
	if !st.DeliveryFailingSince.IsZero() {
		row("Filing results", "failing, since "+since(st.DeliveryFailingSince, now))
	}
	if !st.OK {
		row("Needs attention", st.Reason)
	}
}

// since is a moment as a reader in a shell wants it: when, and how long ago.
func since(when, now time.Time) string {
	ago := now.Sub(when).Round(time.Second)
	switch {
	case ago >= 48*time.Hour:
		return fmt.Sprintf("%s (%d days ago)", when.Local().Format("2006-01-02 15:04"), int(ago.Hours()/24))
	case ago >= time.Hour:
		ago = ago.Round(time.Minute)
		return fmt.Sprintf("%s (%dh%02dm ago)", when.Local().Format("2006-01-02 15:04"),
			int(ago.Hours()), int(ago.Minutes())%60)
	case ago >= time.Minute:
		return fmt.Sprintf("%s (%dm ago)", when.Local().Format("15:04"), int(ago.Minutes()))
	default:
		return fmt.Sprintf("%s (just now)", when.Local().Format("15:04:05"))
	}
}
