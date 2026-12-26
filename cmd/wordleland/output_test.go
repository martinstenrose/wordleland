package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// formatCLI is a CLI over a database with an admin and one player in it.
//
// The admin is made in the store: the CLI's own verb reads the password by
// replacing os.Stdin, which a parallel test cannot do.
func formatCLI(t *testing.T) *cli {
	t.Helper()
	c := newCLI(t)
	if _, err := store.CreateUser(context.Background(), c.db(), store.SystemActor(),
		"admin@example.tld", "not-a-hash", true); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	c.mustRun("", "--as", "admin@example.tld", "player", "add", "--name", "Martin")
	return c
}

func TestListPrintsATable(t *testing.T) {
	t.Parallel()
	c := formatCLI(t)

	want := "" +
		"+--------+--------+--------+-------+\n" +
		"| SLUG   | NAME   | MEMBER | LOGIN |\n" +
		"+--------+--------+--------+-------+\n" +
		"| martin | Martin | yes    | -     |\n" +
		"+--------+--------+--------+-------+\n"
	if got := c.mustRun("", "player", "list"); got != want {
		t.Errorf("player list printed:\n%s\nwant:\n%s", got, want)
	}
}

func TestListJSON(t *testing.T) {
	t.Parallel()
	c := formatCLI(t)

	var got []map[string]any
	out := c.mustRun("", "--json", "player", "list")
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(got) != 1 {
		t.Fatalf("got %d players, want 1:\n%s", len(got), out)
	}
	if got[0]["slug"] != "martin" || got[0]["member"] != true {
		t.Errorf("player = %v, want slug martin and member true", got[0])
	}
	if login, present := got[0]["login"]; !present || login != nil {
		t.Errorf("login = %v (present %v), want null", login, present)
	}
}

// Every list, with nothing in it: a script must get an empty answer in the
// format it asked for, not the sentence a person gets.
func TestEmptyListsStayParseable(t *testing.T) {
	t.Parallel()
	c := newCLI(t)

	for _, args := range [][]string{
		{"player", "list"}, {"identity", "list"}, {"identity", "pending"},
		{"token", "list"}, {"questions", "list"}, {"activity", "list"},
	} {
		if got := c.mustRun("", append([]string{"--json"}, args...)...); got != "[]\n" {
			t.Errorf("--json %v = %q, want an empty array", args, got)
		}
	}
}

// The hint under a table is for a person, and the row in it is whatever
// name somebody chose in Signal.
func TestPendingSendersAsTableAndJSON(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	name := "Ma\trtin\n\x1b[31m🎉"
	guesses := 4
	if err := store.HoldPendingResult(context.Background(), c.db(), "signal", "sender-1", name,
		store.PendingResult{PuzzleNo: 1893, Solved: true, Guesses: &guesses}); err != nil {
		t.Fatal(err)
	}

	out := c.mustRun("", "identity", "pending")
	if !strings.Contains(out, "Claim one with:") {
		t.Errorf("the table lost its hint:\n%s", out)
	}
	if strings.ContainsAny(out, "\x1b\t") {
		t.Errorf("a control character reached the terminal: %q", out)
	}

	var got []struct {
		SeenAs string `json:"seen_as"`
		Held   int    `json:"held"`
	}
	out = c.mustRun("", "--json", "identity", "pending")
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(got) != 1 || got[0].SeenAs != name || got[0].Held != 1 {
		t.Errorf("--json = %+v, want the name exactly as it is stored", got)
	}
}

// An emoji takes two columns and a combining mark none. Counted as runes,
// both rows' borders would be out of line with the header's.
func TestTableBordersLineUp(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := writeTable(&out, []string{"NAME"}, [][]string{{"🎉🎉🎉"}, {"A\u030Ake"}}); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"+--------+\n" +
		"| NAME   |\n" +
		"+--------+\n" +
		"| 🎉🎉🎉 |\n" +
		"| A\u030Ake    |\n" +
		"+--------+\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Refused before it runs: a script that gets an error must not also have
// added the player.
func TestJSONIsRefusedBeforeAWrite(t *testing.T) {
	t.Parallel()
	c := formatCLI(t)

	_, err := c.run("", "--json", "--as", "admin@example.tld", "player", "add", "--name", "Second")
	if err == nil || !strings.Contains(err.Error(), "player add has no --json output") {
		t.Errorf("--json player add: error = %v, want one naming the command", err)
	}
	if out := c.mustRun("", "player", "list"); strings.Contains(out, "second") {
		t.Errorf("the refused command wrote anyway:\n%s", out)
	}

	// Not serve or placing-test: with the refusal gone those would run.
	for _, command := range []string{"version", "backfill", "ask"} {
		_, err := c.run("", "--json", command)
		if err == nil || !strings.Contains(err.Error(), "has no --json output") {
			t.Errorf("--json %s: error = %v, want a refusal", command, err)
		}
	}
}

func TestActivityShowJSON(t *testing.T) {
	t.Parallel()
	c := formatCLI(t)
	var events []struct {
		ID int64 `json:"id"`
	}
	list := c.mustRun("", "--json", "activity", "list", "--kind", "players")
	if err := json.Unmarshal([]byte(list), &events); err != nil || len(events) != 1 {
		t.Fatalf("want one event as JSON, got %v:\n%s", err, list)
	}
	id := strconv.FormatInt(events[0].ID, 10)

	var got struct {
		Action string         `json:"action"`
		Detail map[string]any `json:"detail"`
	}
	out := c.mustRun("", "--json", "activity", "show", "--id", id)
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON with the detail as an object: %v\n%s", err, out)
	}
	if got.Action != "player.created" || len(got.Detail) == 0 {
		t.Errorf("got %+v, want the action and its detail", got)
	}
}

// The report is still JSON when no server answers, and the command still
// fails: the exit code means the same in every format.
func TestDiagnosticsJSON(t *testing.T) {
	t.Parallel()
	c := newStatusCLI(t)

	read := func(out string) map[string]any {
		t.Helper()
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		return got
	}

	out, err := c.run("", "--json", "diagnostics")
	if err == nil {
		t.Error("diagnostics with no server running succeeded")
	}
	if got := read(out); got["server"] != nil || got["last_result_at"] != nil {
		t.Errorf("got %v, want a null server and no last result", got)
	}

	startStatus(t, c, nil)
	server, ok := read(c.mustRun("", "--json", "diagnostics"))["server"].(map[string]any)
	if !ok || server["version"] == "" || server["bridge"] != nil {
		t.Errorf("server = %v, want a version and a null bridge", server)
	}
}

// A stopped bridge fails the command, and says why in the record too.
func TestDiagnosticsRecordOfAStoppedBridge(t *testing.T) {
	t.Parallel()
	b := &bridgeStatus{Why: "it panicked"}

	if err := bridgeFailure(b); err == nil || !strings.Contains(err.Error(), "it panicked") {
		t.Errorf("bridgeFailure = %v, want an error with the reason", err)
	}
	r := newDiagnosticsRecord(store.Freshness{}, serverStatus{Bridge: b}, true).Server.Bridge
	if r.Running || r.StoppedReason == nil || *r.StoppedReason != "it panicked" {
		t.Errorf("record = %+v, want it stopped with the reason", r)
	}
}
