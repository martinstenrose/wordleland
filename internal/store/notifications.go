package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// PlayerChange is a result a player entered or changed themselves, as the
// activity log recorded it.
type PlayerChange struct {
	At         time.Time
	PlayerName string
	PlayerSlug string
	// Result is what they filed; Previous what it replaced, nil when they
	// added a result where there was none.
	Result   Result
	Previous *Result
}

// PlayerChangesSince lists the results players have entered or changed
// for themselves that userID has not yet seen, newest first, at most limit
// of them, with how many there are in all.
//
// "Seen" is having opened the admin's activity log since: see
// MarkActivitySeen. A player may correct any day of their own, and this is
// what stands in for a limit on how far back — an admin is told.
func PlayerChangesSince(ctx context.Context, q Querier, userID int64, limit int) ([]PlayerChange, int, error) {
	const where = `
		FROM activity_log a
		JOIN players p ON p.id = a.subject_id
		WHERE a.actor_kind = ? AND a.subject_type = ? AND a.action IN (?, ?)
		  AND a.id > (SELECT activity_seen_id FROM users WHERE id = ?)`
	args := []any{ActorPlayer, SubjectResult, ActionResultCreated, ActionResultUpdated, userID}

	var total int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count player changes: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	rows, err := q.QueryContext(ctx, `SELECT a.at, p.name, p.slug, COALESCE(a.detail, '')`+where+`
		ORDER BY a.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, fmt.Errorf("read player changes: %w", err)
	}
	defer rows.Close()

	type score struct {
		PuzzleNo int  `json:"puzzle_no"`
		Solved   bool `json:"solved"`
		HardMode bool `json:"hard_mode"`
		Guesses  *int `json:"guesses"`
	}
	var out []PlayerChange
	for rows.Next() {
		var (
			c      PlayerChange
			detail string
		)
		if err := rows.Scan(&c.At, &c.PlayerName, &c.PlayerSlug, &detail); err != nil {
			return nil, 0, fmt.Errorf("scan player change: %w", err)
		}
		var d struct {
			score
			Previous *score `json:"previous"`
		}
		// A detail that does not parse still happened; it is listed with
		// no score rather than left out of the count's company.
		_ = json.Unmarshal([]byte(detail), &d)
		c.Result = Result{PuzzleNo: d.PuzzleNo, Solved: d.Solved, HardMode: d.HardMode, Guesses: d.Guesses}
		if d.Previous != nil {
			c.Previous = &Result{PuzzleNo: d.PuzzleNo, Solved: d.Previous.Solved, HardMode: d.Previous.HardMode, Guesses: d.Previous.Guesses}
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// MarkActivitySeen records that userID has seen the activity log as it
// stands. It is not itself an activity: reading the log is not a change
// to anything the log is about.
func MarkActivitySeen(ctx context.Context, q Querier, userID int64) error {
	if _, err := q.ExecContext(ctx, `
		UPDATE users SET activity_seen_id = (SELECT COALESCE(MAX(id), 0) FROM activity_log)
		WHERE id = ?`, userID); err != nil {
		return fmt.Errorf("mark activity seen: %w", err)
	}
	return nil
}
