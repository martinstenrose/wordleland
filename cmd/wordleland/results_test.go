package main

import (
	"context"
	"strings"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// results set takes the grid as rows of letters, since a shell has no
// squares to type, and files it with the score.
//
// Serial, like the test below: creating the admin swaps os.Stdin for the
// password, which is the whole process's.
func TestResultsSetTakesAGrid(t *testing.T) {
	c := newCLI(t)
	c.mustRun("correct horse battery staple\n",
		"user", "create", "--email", "admin@example.tld", "--admin")
	c.mustRun("", "--as", "admin@example.tld", "player", "add", "--name", "Martin")

	out := c.mustRun("", "--as", "admin@example.tld", "results", "set",
		"--player", "martin", "--puzzle", "1893", "--guesses", "3", "--grid", "nynny/GGNYN/ggggg")
	if !strings.Contains(out, "with its grid") {
		t.Errorf("the output does not say the grid was filed:\n%s", out)
	}

	db := c.db()
	martin, err := store.PlayerBySlug(context.Background(), db, "martin")
	if err != nil {
		t.Fatalf("PlayerBySlug: %v", err)
	}
	got, err := store.ResultFor(context.Background(), db, 1893, martin.ID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if got.Grid != "nynny/ggnyn/ggggg" {
		t.Errorf("stored grid = %q, want the three rows given", got.Grid)
	}
}

// A grid that is not rows of g, y and n, or that does not have a row per
// guess, is refused and nothing is written: a grid beside a score it
// contradicts is worse than no grid.
func TestResultsSetRefusesAGridThatIsWrong(t *testing.T) {
	c := newCLI(t)
	c.mustRun("correct horse battery staple\n",
		"user", "create", "--email", "admin@example.tld", "--admin")
	c.mustRun("", "--as", "admin@example.tld", "player", "add", "--name", "Martin")

	for name, grid := range map[string]string{
		"not letters of a grid":  "hello/world",
		"a row too few":          "nynny/ggggg",
		"a solve that never won": "nynny/ggnyn/ggggn",
	} {
		_, err := c.run("", "--as", "admin@example.tld", "results", "set",
			"--player", "martin", "--puzzle", "1893", "--guesses", "3", "--grid", grid)
		if err == nil {
			t.Errorf("%s: --grid %s was accepted", name, grid)
		}
	}

	db := c.db()
	martin, _ := store.PlayerBySlug(context.Background(), db, "martin")
	if _, err := store.ResultFor(context.Background(), db, 1893, martin.ID); err == nil {
		t.Error("a refused grid still filed a result")
	}
}
