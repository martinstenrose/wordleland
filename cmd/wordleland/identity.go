package main

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
)

func runIdentity(e *env, args []string) error {
	return dispatch(e, "identity", []subcommand{
		{"pending", "list senders whose results are held", identityPending},
		{"claim", "map a held sender to a player and replay their results", identityClaim},
		{"discard", "drop a sender's held results without creating a player", identityDiscard},
		{"add", "map a sender to a player directly", identityAdd},
		{"list", "list claimed identities", identityList},
		{"reassign", "repoint a claimed identity to a different player", identityReassign},
	}, args)
}

func identityPending(e *env, args []string) error {
	fs := flagSet(e, "identity pending")
	if err := fs.Parse(args); err != nil {
		return err
	}

	senders, err := store.ListPendingSenders(e.ctx, e.db)
	if err != nil {
		return err
	}

	type record struct {
		Source     string     `json:"source"`
		ExternalID string     `json:"external_id"`
		SeenAs     *string    `json:"seen_as"`
		Held       int        `json:"held"`
		FirstSeen  *time.Time `json:"first_seen"`
		LastSeen   *time.Time `json:"last_seen"`
	}
	records := make([]record, 0, len(senders))
	t := table{
		columns: []string{"SOURCE", "EXTERNAL ID", "SEEN AS", "HELD", "FIRST", "LAST"},
		empty:   "No unclaimed senders.",
		note:    "Claim one with: wordleland identity claim --player <slug> --source <source> --external-id <id>",
	}
	for _, s := range senders {
		t.rows = append(t.rows, []string{
			s.Source, s.ExternalID, orDash(s.DisplayHint), strconv.Itoa(s.Count),
			s.FirstSeen.Local().Format(time.DateOnly),
			s.LastSeen.Local().Format(time.DateOnly),
		})
		records = append(records, record{
			s.Source, s.ExternalID, orNull(s.DisplayHint), s.Count,
			jsonTime(s.FirstSeen), jsonTime(s.LastSeen),
		})
	}
	return e.printList(t, records)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func identityClaim(e *env, args []string) error {
	return linkIdentity(e, args, "claim", store.ActionIdentityClaimed, true)
}

func identityAdd(e *env, args []string) error {
	return linkIdentity(e, args, "add", store.ActionIdentityAdded, false)
}

// linkIdentity backs both claim and add. They differ only in whether held
// results are required: claim is for a sender seen in the group, add is for
// one whose id is already known. Both replay, because replay is a property of
// creating the mapping — otherwise add would orphan anything held.
func linkIdentity(e *env, args []string, verb, action string, requireHeld bool) error {
	fs := flagSet(e, "identity "+verb)
	player := fs.String("player", "", "slug of the player")
	source := fs.String("source", "signal", "identity source")
	externalID := fs.String("external-id", "", "the sender's stable id; for Signal, their account UUID")
	dryRun := fs.Bool("dry-run", false, "report what would happen without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireFlag(*player, "player"); err != nil {
		return err
	}
	if err := requireFlag(*externalID, "external-id"); err != nil {
		return err
	}

	actor, err := e.actor()
	if err != nil {
		return err
	}
	target, err := e.lookupPlayer(*player)
	if err != nil {
		return err
	}

	if requireHeld {
		held, _, err := store.PendingResultsFor(e.ctx, e.db, *source, *externalID)
		if err != nil {
			return err
		}
		if len(held) == 0 {
			return fmt.Errorf("nothing held for %s/%s.\n"+
				"Run 'wordleland identity pending' to see who has posted, "+
				"or use 'identity add' if you already know the id",
				*source, *externalID)
		}
	}

	summary, err := store.LinkIdentity(e.ctx, e.db, actor, target.ID, *source, *externalID, action, *dryRun)
	if errors.Is(err, store.ErrIdentityTaken) {
		return fmt.Errorf("%s/%s is already mapped to a player", *source, *externalID)
	}
	if err != nil {
		return err
	}

	prefix := ""
	if *dryRun {
		prefix = "Would have "
	}
	fmt.Fprintf(e.out, "%slinked %s/%s to %s.\n", prefix, *source, *externalID, target.Slug)
	fmt.Fprintf(e.out, "  %d result(s) replayed, %d updated, %d skipped.\n",
		summary.Replayed, summary.Updated, summary.Skipped)

	if summary.Skipped > 0 {
		// Skipped rows are discarded, so say why rather than leaving a
		// number to be puzzled over later. The tense follows the mode: a dry
		// run has dropped nothing yet.
		dropped := "Their held copies have been dropped, since they can never apply."
		if *dryRun {
			dropped = "Their held copies would be dropped, since they can never apply."
		}
		fmt.Fprintln(e.out,
			"  Skipped results already had a hand-entered value, which wins.\n  "+dropped)
	}
	if *dryRun {
		fmt.Fprintln(e.out, "\nNothing was written. Re-run without --dry-run to apply.")
	}
	return nil
}

func identityDiscard(e *env, args []string) error {
	fs := flagSet(e, "identity discard")
	source := fs.String("source", "signal", "identity source")
	externalID := fs.String("external-id", "", "the sender's stable id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireFlag(*externalID, "external-id"); err != nil {
		return err
	}

	actor, err := e.actor()
	if err != nil {
		return err
	}

	discarded, err := store.DiscardPendingResults(e.ctx, e.db, actor, *source, *externalID)
	if errors.Is(err, store.ErrNoPendingResults) {
		return fmt.Errorf("nothing held for %s/%s", *source, *externalID)
	}
	if err != nil {
		return err
	}

	fmt.Fprintf(e.out, "Discarded %d held result(s) for %s/%s. No player was created.\n",
		discarded, *source, *externalID)
	return nil
}

func identityList(e *env, args []string) error {
	fs := flagSet(e, "identity list")
	playerSlug := fs.String("player", "", "slug of the player to scope the list to")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var playerID *int64
	if *playerSlug != "" {
		player, err := e.lookupPlayer(*playerSlug)
		if err != nil {
			return err
		}
		playerID = &player.ID
	}

	claimed, err := store.ListClaimedIdentities(e.ctx, e.db, playerID)
	if err != nil {
		return err
	}

	type record struct {
		Source     string  `json:"source"`
		ExternalID string  `json:"external_id"`
		SeenAs     *string `json:"seen_as"`
		Player     string  `json:"player"`
	}
	records := make([]record, 0, len(claimed))
	t := table{
		columns: []string{"SOURCE", "EXTERNAL ID", "SEEN AS", "PLAYER"},
		empty:   "No claimed identities.",
	}
	for _, c := range claimed {
		t.rows = append(t.rows, []string{c.Source, c.ExternalID, orDash(c.DisplayHint), c.PlayerSlug})
		records = append(records, record{c.Source, c.ExternalID, orNull(c.DisplayHint), c.PlayerSlug})
	}
	return e.printList(t, records)
}

func identityReassign(e *env, args []string) error {
	fs := flagSet(e, "identity reassign")
	player := fs.String("player", "", "slug of the player to reassign the identity to")
	source := fs.String("source", "signal", "identity source")
	externalID := fs.String("external-id", "", "the sender's stable id")
	moveResults := fs.Bool("move-results", false,
		"also move results this identity wrote to the new player, where the new player has no result for that puzzle")
	dryRun := fs.Bool("dry-run", false, "report what would happen without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireFlag(*player, "player"); err != nil {
		return err
	}
	if err := requireFlag(*externalID, "external-id"); err != nil {
		return err
	}

	actor, err := e.actor()
	if err != nil {
		return err
	}
	target, err := e.lookupPlayer(*player)
	if err != nil {
		return err
	}

	summary, err := store.ReassignIdentity(e.ctx, e.db, actor, *source, *externalID, target.ID, *moveResults, *dryRun)
	if errors.Is(err, store.ErrIdentityNotFound) {
		return fmt.Errorf("nothing claimed for %s/%s.\n"+
			"Run 'wordleland identity list' to see current mappings, or "+
			"'identity claim'/'identity add' to create one", *source, *externalID)
	}
	if err != nil {
		return err
	}

	prefix := ""
	if *dryRun {
		prefix = "Would have "
	}
	fmt.Fprintf(e.out, "%sreassigned %s/%s from %s to %s.\n",
		prefix, *source, *externalID, summary.OldPlayerSlug, summary.NewPlayerSlug)

	if *moveResults {
		verb := "moved"
		if *dryRun {
			verb = "would be moved"
		}
		fmt.Fprintf(e.out, "  %d result(s) %s, %d left with %s (already recorded there).\n",
			summary.Moved, verb, summary.Left, summary.OldPlayerSlug)
		if summary.Untracked > 0 {
			fmt.Fprintf(e.out, "  %d more automated result(s) for %s predate identity tracking "+
				"(or came from some other automated path) and were left alone, since which of them "+
				"belong to this identity can't be known. Check them, and move any that do with:\n"+
				"    wordleland --as <you> results set --player %s --puzzle <n> --guesses <n>\n",
				summary.Untracked, summary.OldPlayerSlug, summary.NewPlayerSlug)
		}
	}
	if *dryRun {
		fmt.Fprintln(e.out, "\nNothing was written. Re-run without --dry-run to apply.")
	}
	return nil
}
