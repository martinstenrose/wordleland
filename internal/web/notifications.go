package web

import (
	"net/http"
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// Notifications: what wants an admin's attention, from any page.
//
// The avatar's badge counts them and the list opens at the top of the
// account menu. The badge used to say one thing — senders are waiting —
// and nothing about a bridge that had stopped or a board that had gone
// quiet. Those were on Diagnostics, a page you have to think to open, and
// the container's "unhealthy" that used to bring the news went when the
// services merged. This is that signal brought back to where the admin
// already is.
//
// Everything listed is read from what the pages it leads to already hold —
// the bridge's own state, the freshness Diagnostics leads with, the
// pending count, the activity log — so the list cannot say something those
// pages do not. Nothing can be dismissed from it: an item goes when what
// it reports is dealt with, and for a player's change that is the admin
// having opened the activity log.
//
// Only an admin has any today, and with none the menu is as it was.

// reconnectingAfter is how long the bridge may be reconnecting before it
// is listed. signal-cli drops and regains its connection in the
// ordinary course of a day, and results posted meanwhile are fetched once
// it is back, so a short gap is not news.
const reconnectingAfter = 10 * time.Minute

// playerChangesShown is how many of the players' own changes are listed
// one by one before the rest are counted.
const playerChangesShown = 3

// notification is one row of the list.
type notification struct {
	// Tone is "bad" for what is broken, "warn" for what is worth a look,
	// and empty for what is only waiting.
	Tone  string
	Icon  string
	Title string
	Sub   string
	// Clock says since when, where that is known; it is drawn on the
	// second line, after Sub.
	Clock string
	Href  string
}

// notifications is the list: its rows, worst first.
type notifications struct {
	Items []notification
}

// Count is the figure on the avatar.
func (n notifications) Count() int { return len(n.Items) }

// Tone colours the figure by the worst thing listed.
func (n notifications) Tone() string {
	tone := ""
	for _, item := range n.Items {
		switch {
		case item.Tone == "bad":
			return "bad"
		case item.Tone == "warn":
			tone = "warn"
		}
	}
	return tone
}

// notificationsFor gathers the list for an admin. A part that cannot be
// read is logged and left out: the list is beside the page, and a page is
// not failed over it.
func (s *Server) notificationsFor(r *http.Request, t translator, admin store.User, fresh store.Freshness, now time.Time) notifications {
	var bad, warn, waiting []notification

	if s.bridge != nil {
		alive, _ := s.bridge.Alive()
		st := s.bridge.Status()
		switch {
		case !alive:
			bad = append(bad, notification{
				Tone: "bad", Icon: "chat_error", Href: "/admin/diagnostics",
				Title: t.T("notif.bridgeDown.title"), Sub: t.T("notif.bridgeDown.sub"),
			})
		case !st.Connected && !st.Since.IsZero() && now.Sub(st.Since) >= reconnectingAfter:
			warn = append(warn, notification{
				Tone: "warn", Icon: "sync", Href: "/admin/diagnostics",
				Title: t.T("notif.reconnecting.title"), Sub: t.T("notif.reconnecting.sub"),
				Clock: sinceText(t, st.Since, now),
			})
		}
	}
	if !fresh.LastResultAt.IsZero() && now.Sub(fresh.LastResultAt) > staleAfter {
		warn = append(warn, notification{
			Tone: "warn", Icon: "schedule", Href: "/admin/diagnostics",
			Title: t.T("notif.stale.title"), Sub: t.T("notif.stale.sub"),
			Clock: sinceText(t, fresh.LastResultAt, now),
		})
	}
	if fresh.PendingResults > 0 {
		waiting = append(waiting, notification{
			Icon: "inbox", Href: "/admin/pending",
			Title: t.TN("notif.pending.title", fresh.PendingResults), Sub: t.T("notif.pending.sub"),
		})
	}

	changes, total, err := store.PlayerChangesSince(r.Context(), s.db, admin.ID, playerChangesShown)
	if err != nil {
		s.logger.Error("read player changes for notifications", "error", err)
	}
	for _, c := range changes {
		// To the log, not to the day: the log is where the change is
		// recorded with what it replaced, opening it is what marks the
		// change as seen, and the day is one press on from there.
		item := notification{Icon: "edit", Href: "/admin/activity?kind=" + store.ActivityResults, Clock: sinceText(t, c.At, now)}
		day := t.Puzzle(c.Result.PuzzleNo)
		if date, err := wordle.DateForPuzzle(c.Result.PuzzleNo); err == nil {
			day = shortDay(t, date)
		}
		if c.Previous == nil {
			item.Title = t.T("notif.player.added", c.PlayerName)
			item.Sub = t.T("notif.player.addedSub", day, shareScore(c.Result))
		} else {
			item.Title = t.T("notif.player.changed", c.PlayerName)
			item.Sub = t.T("notif.player.changedSub", day, shareScore(*c.Previous), shareScore(c.Result))
		}
		waiting = append(waiting, item)
	}
	if more := total - len(changes); more > 0 {
		waiting = append(waiting, notification{
			Icon: "history", Href: "/admin/activity?kind=" + store.ActivityResults,
			Title: t.TN("notif.player.more", more), Sub: t.T("notif.player.moreSub"),
		})
	}

	return notifications{Items: append(append(bad, warn...), waiting...)}
}
