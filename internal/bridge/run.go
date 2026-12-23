package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/martinstenrose/wordleland/internal/config"
)

const (
	// queueSize buffers between the reader and the worker, so a slow write
	// cannot stall reading from the websocket.
	queueSize = 256
	// drainTimeout bounds how long shutdown waits for queued results.
	drainTimeout = 10 * time.Second

	// Verification retries quickly at first because signal-cli routinely
	// takes a few seconds longer to start than the app does; the app
	// connecting first is the ordinary case, not a fault.
	//
	// The budget is deliberately short — about two minutes — because
	// exhausting it is not the end of the attempt. It falls through to the
	// hourly re-check, so a slow dependency costs a delayed answer rather
	// than no answer.
	minVerifyDelay    = 2 * time.Second
	maxVerifyDelay    = 30 * time.Second
	maxVerifyAttempts = 8

	// reverifyInterval re-asks the same question later, because the answer
	// can change without anything here changing: the bot can be removed
	// from the group, or the group migrated, and the bridge then behaves
	// exactly as a misconfigured one does — connected, healthy, silent.
	// Two local HTTP calls an hour costs nothing.
	reverifyInterval = time.Hour
)

// Bridge is a running Signal bridge.
type Bridge struct {
	health   *health
	source   *websocketSource
	filer    *filer
	verifier *verifier
	logger   *slog.Logger

	// sleep is swapped in tests so the quick retries cost no real time.
	sleep func(context.Context, time.Duration)
}

// New builds a bridge. It does not connect: that happens in Run.
//
// announce may be nil, meaning the bridge receives without ever posting
// back — unconfigured, or turned off with SIGNAL_ANNOUNCE_MONTHS,
// SIGNAL_ANNOUNCE_DAYS and SIGNAL_ANNOUNCE_WEEKS. respond may be nil the
// same way, meaning a message that mentions the bot is treated as any other
// conversation.
//
// client is the Client the app posts to the group with, when it posts.
// It must be the same one: a reply that quotes one of the bot's posts is
// matched against what this client sent, and a second client would have
// sent nothing. Nil builds one, for a bridge that only receives.
func New(cfg config.Bridge, client *Client, deliver Deliverer, announce Announcer, respond Responder, logger *slog.Logger) (*Bridge, error) {
	h := newHealth(time.Now)
	source, err := newWebsocketSource(cfg.SignalAPIURL, cfg.SignalAccount, logger, h)
	if err != nil {
		return nil, fmt.Errorf("signal source: %w", err)
	}
	h.describe(cfg.SignalAccount, cfg.SignalGroupID)
	f := newFiler(cfg.SignalGroupID, deliver, announce, respond, logger, h)
	if respond != nil {
		// Only with replies: the reaction and the typing indicator are
		// the signs of a question being read, and there is no question
		// without an answer coming.
		if client == nil {
			if client, err = NewClient(cfg.SignalAPIURL, cfg.SignalAccount, cfg.SignalGroupID); err != nil {
				return nil, fmt.Errorf("signal client: %w", err)
			}
		}
		f.presence = client
		f.posts = client
	}
	return &Bridge{
		health:   h,
		source:   source,
		filer:    f,
		verifier: newVerifier(cfg.SignalAPIURL, cfg.SignalAccount, cfg.SignalGroupID),
		logger:   logger,
		sleep:    sleepContext,
	}, nil
}

// Status reports what the bridge is doing, for the diagnostics page.
func (b *Bridge) Status() Status { return b.health.snapshot() }

// Run reads until the context is cancelled, then drains what is in hand.
//
// It returns only when reading has stopped. The caller supervises it: a
// panic in here must not take the web server with it, and a bridge that
// exits while still configured is a fault the health probe reports. The
// Supervisor's recover covers this goroutine only; the worker and the
// answers each recover on their own, in handle and in ask.
func (b *Bridge) Run(ctx context.Context) error {
	queue := make(chan Message, queueSize)
	done := make(chan struct{})

	// The worker owns everything slow. The reader hands over and moves on.
	go func() {
		defer close(done)
		for m := range queue {
			// Deliberately not ctx: on shutdown the queue is drained with
			// its own deadline, so results already in hand still get a
			// chance to land rather than being cancelled mid-flight.
			b.filer.handle(context.WithoutCancel(ctx), m)
		}
	}()

	// Alongside the reader, not before it: a configuration that cannot work
	// is worth saying loudly, but signal-cli is often still starting when
	// we are, and refusing to read until it answers would turn a slow
	// dependency into an outage.
	go b.verify(ctx)

	err := b.source.Run(ctx, queue)

	close(queue)
	// One deadline for both waits, as a context rather than a channel: a
	// channel from time.After is consumed by the first select that takes
	// it, and the second would then wait for ever.
	drain, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	select {
	case <-done:
	case <-drain.Done():
		// The worker may still be handling a message, and could hand a
		// question to ask() while a wait for answers is running, which
		// the WaitGroup forbids. Nothing left to wait for cleanly.
		b.logger.Warn("gave up draining queued results", "timeout", drainTimeout)
		return err
	}
	// The worker is done, so nothing can start another answer. One being
	// worked out beside it gets the rest of the same deadline: a question
	// is not a result, but an answer already being typed should not be cut
	// off mid-sentence for nothing.
	answered := make(chan struct{})
	go func() {
		b.filer.wait()
		close(answered)
	}()
	select {
	case <-answered:
	case <-drain.Done():
		b.logger.Warn("gave up waiting for an answer in progress", "timeout", drainTimeout)
	}
	return err
}

// verify asks signal-cli whether this configuration can work: at once, then
// hourly, and again whenever the connection to it comes back.
//
// The result is reported, never fatal. A wrong account or group is not
// fixed by restarting, so failing the liveness probe would only cost the
// board its uptime — the same reasoning that keeps a disconnected bridge
// green. What it must not do is stay quiet: silence is exactly what this
// failure already looks like.
func (b *Bridge) verify(ctx context.Context) {
	for ctx.Err() == nil {
		b.verifyNow(ctx)
		b.reverify(ctx)
	}
}

// verifyNow asks until signal-cli answers, or the quick retries run out.
func (b *Bridge) verifyNow(ctx context.Context) {
	delay := minVerifyDelay
	for attempt := 1; ; attempt++ {
		result, err := b.verifier.check(ctx)
		if err == nil {
			// Whatever connection came up while this was asking has its
			// answer now, and would only have it asked again.
			select {
			case <-b.health.reconnected:
			default:
			}
			b.report(result, b.health.snapshot().Verification)
			return
		}
		if ctx.Err() != nil {
			return
		}
		if attempt >= maxVerifyAttempts {
			// Hand off rather than give up. These fast retries exist for
			// the ordinary case of signal-cli starting a few seconds after
			// us; exhausting them means something slower is wrong, and
			// abandoning the check there would leave the configuration
			// unverified for the life of the process. The hourly ticker
			// costs nothing, and signal-cli coming back asks at once.
			b.logger.Warn("could not verify the signal configuration yet; "+
				"signal-cli did not answer, and will be asked again hourly "+
				"and when the connection to it comes back",
				"attempts", attempt, "error", err)
			return
		}
		b.logger.Debug("signal not ready to verify against yet, retrying",
			"attempt", attempt, "in", delay, "error", err)
		b.sleep(ctx, delay)
		if delay < maxVerifyDelay {
			delay *= 2
		}
	}
}

// report records a verification and says something only when the verdict
// changes.
//
// Only on change, deliberately. An hourly line saying the configuration is
// still fine is noise that teaches a reader to skip these, and an hourly
// line saying it is still broken buries the one that said it first.
func (b *Bridge) report(result Verification, previous Verification) {
	b.health.verified(result)

	if previous.Done && previous.OK() == result.OK() {
		return
	}
	if result.OK() {
		if previous.Done {
			b.logger.Info("the signal configuration works again",
				"was", previous.Problem)
			return
		}
		b.logger.Info("signal configuration verified",
			"account_registered", true, "group_matched", true)
		return
	}
	// Error, not Warn: the bridge will look perfectly healthy and file
	// nothing, and this line is the only warning anybody gets.
	b.logger.Error("the signal configuration cannot work; "+
		"the bridge will connect and receive nothing",
		"problem", result.Problem)
}

// reverify keeps asking, because the answer can change on its own.
//
// Nothing here has to be edited for a working bridge to stop working: being
// removed from the group produces the same connected, healthy silence a
// wrong group id does, and the startup check has long since passed.
//
// It returns when the connection to signal-cli comes back, for the caller
// to ask straight away. A signal-cli that was down past the quick retries
// otherwise left the configuration unconfirmed for up to an hour after it
// was up and delivering, and a restarted one may not be the one that was
// asked before.
func (b *Bridge) reverify(ctx context.Context) {
	ticker := time.NewTicker(reverifyInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-b.health.reconnected:
			return
		case <-ticker.C:
			result, err := b.verifier.check(ctx)
			if err != nil {
				// Unreachable is not wrong. The websocket's own reconnect
				// loop is the thing that reports signal-cli being down.
				b.logger.Debug("could not re-verify the signal configuration", "error", err)
				continue
			}
			b.report(result, b.health.snapshot().Verification)
		}
	}
}
