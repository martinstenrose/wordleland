package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/width"
)

// jsonOutput holds the commands --json applies to: the ones that answer
// with data.
var jsonOutput = map[string]bool{
	"activity list":    true,
	"activity show":    true,
	"diagnostics":      true,
	"identity list":    true,
	"identity pending": true,
	"player list":      true,
	"questions list":   true,
	"slug show":        true,
	"token list":       true,
}

// checkJSON refuses --json on a command that would ignore it. It is asked
// before the command runs: a script that gets prose where it expected JSON
// should not also have made the change.
func checkJSON(asJSON bool, command string) error {
	if !asJSON || jsonOutput[command] {
		return nil
	}
	return fmt.Errorf("%s has no --json output", command)
}

// table is a listing as a person reads it.
type table struct {
	columns []string
	rows    [][]string
	// empty is said instead of a table with no rows, and note after one
	// that has some. Neither is data, so neither reaches --json.
	empty string
	note  string
}

// printList prints a listing as a table, or records, the same listing with
// its types, for --json. records must be a slice that is not nil, so that
// nothing found is [] rather than null.
func (e *env) printList(t table, records any) error {
	if e.json {
		return e.printJSON(records)
	}
	if len(t.rows) == 0 {
		_, err := fmt.Fprintln(e.out, t.empty)
		return err
	}
	if err := writeTable(e.out, t.columns, t.rows); err != nil {
		return err
	}
	if t.note != "" {
		_, err := fmt.Fprintf(e.out, "\n%s\n", t.note)
		return err
	}
	return nil
}

func (e *env) printJSON(v any) error {
	enc := json.NewEncoder(e.out)
	enc.SetIndent("", "  ")
	// The escaping is for JSON inside HTML, which this is not.
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// writeTable draws rows the way a SQL client does.
func writeTable(out io.Writer, columns []string, rows [][]string) error {
	lines := append([][]string{columns}, rows...)
	widths := make([]int, len(columns))
	for _, line := range lines {
		for i, cell := range line {
			widths[i] = max(widths[i], displayWidth(oneLine(cell)))
		}
	}

	var b strings.Builder
	rule := func() {
		for _, w := range widths {
			b.WriteString("+" + strings.Repeat("-", w+2))
		}
		b.WriteString("+\n")
	}
	rule()
	for n, line := range lines {
		for i, cell := range line {
			cell = oneLine(cell)
			b.WriteString("| " + cell + strings.Repeat(" ", widths[i]-displayWidth(cell)+1))
		}
		b.WriteString("|\n")
		if n == 0 {
			rule()
		}
	}
	rule()
	_, err := io.WriteString(out, b.String())
	return err
}

// oneLine keeps a cell inside its cell. Display names and questions are
// whatever somebody typed into Signal: a newline or a tab in one would
// break the row, and an escape sequence would be obeyed by the terminal.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// displayWidth is how many columns a terminal gives s. An emoji in a
// display name takes two and a combining mark none, so counting runes
// would push the border out of line.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		case width.LookupRune(r).Kind() == width.EastAsianWide,
			width.LookupRune(r).Kind() == width.EastAsianFullwidth:
			n += 2
		default:
			n++
		}
	}
	return n
}

// jsonTime is a time for --json: UTC and whole seconds, which is the one
// form jq's fromdate reads. A zero time is null.
func jsonTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC().Truncate(time.Second)
	return &t
}

func jsonTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return jsonTime(*t)
}

// orNull is s for --json, with an empty one as null.
func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
