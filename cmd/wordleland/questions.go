package main

import (
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
)

func runQuestions(e *env, args []string) error {
	return dispatch(e, "questions", []subcommand{
		{"list", "list questions the Signal bot could not answer (kept 30 days)", questionsList},
	}, args)
}

// questionsList is the owner's to-do list for the bot: what the group asked
// that it could not place, newest first. Text and date only — there is no
// sender to show.
func questionsList(e *env, args []string) error {
	fs := flagSet(e, "questions list")
	if err := fs.Parse(args); err != nil {
		return err
	}

	questions, err := store.ListUnansweredQuestions(e.ctx, e.db)
	if err != nil {
		return err
	}

	type record struct {
		AskedAt  *time.Time `json:"asked_at"`
		Question string     `json:"question"`
	}
	records := make([]record, 0, len(questions))
	t := table{columns: []string{"ASKED", "QUESTION"}, empty: "No unanswered questions."}
	for _, q := range questions {
		t.rows = append(t.rows, []string{q.AskedAt.Local().Format(time.DateOnly), q.Question})
		records = append(records, record{jsonTime(q.AskedAt), q.Question})
	}
	return e.printList(t, records)
}
