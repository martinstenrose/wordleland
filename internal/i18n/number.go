package i18n

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// numberFormat is how one locale writes a number: what separates the
// fractional part, and what groups the thousands.
//
// English went without grouping for a long time, because the puzzle numbers
// read better as "1918" than "1,918". Those go through Identifier now, which
// never groups, so a count can be written the way English writes one:
// "2,153 puzzles logged".
type numberFormat struct {
	decimal string
	group   string
}

// English groups with a comma; Swedish with a space, and puts a comma
// before the fraction.
var numberFormats = map[string]numberFormat{
	"en": {decimal: ".", group: ","},
	"sv": {decimal: ",", group: " "},
}

// Integer formats a whole number for display.
func Integer(locale string, value int) string {
	return localizeNumber(locale, strconv.Itoa(value))
}

// Identifier formats a number that names a thing rather than counting one —
// a Wordle puzzle number, above all.
//
// It is the same digits in every language, because grouping them is what a
// reader does to a quantity: "#1.918" invites the eye to read a magnitude out
// of a name, and nobody writes a house number or a flight number that way
// either. English arrived at this by having no grouping to apply; Swedish
// gets it on purpose.
func Identifier(value int) string {
	return strconv.Itoa(value)
}

// Decimal formats a fixed-precision decimal for display.
func Decimal(locale string, value float64, places int) string {
	raw := strconv.FormatFloat(value, 'f', places, 64)
	return localizeNumber(locale, raw)
}

// Gap formats a difference between two figures that are not equal, to the
// precision those figures are shown with.
//
// Two averages a few thousandths apart are ranked apart and both print the
// same, and the gap between them rounded the same way prints as "0.00" — a
// lead of nothing, beside a table that says there is one. Such a gap is
// given as under the smallest figure that can be shown: "<0.01".
func Gap(locale string, value float64, places int) string {
	smallest := math.Pow(10, -float64(places))
	if value > 0 && value < smallest/2 {
		return "<" + Decimal(locale, smallest, places)
	}
	return Decimal(locale, value, places)
}

// Sprintf applies locale-aware formatting to numeric arguments while
// preserving the catalogue's existing fmt verbs. That covers counts inside
// translated sentences as well as numbers preformatted by page builders.
func Sprintf(locale, format string, args ...any) string {
	if _, ok := numberFormats[locale]; !ok {
		return fmt.Sprintf(format, args...)
	}
	localized := make([]any, len(args))
	for i, arg := range args {
		switch arg.(type) {
		case int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64,
			float32, float64:
			localized[i] = localNumber{locale: locale, value: arg}
		default:
			localized[i] = arg
		}
	}
	return fmt.Sprintf(format, localized...)
}

// localNumber keeps the original fmt verb, width and precision, then
// localizes the resulting digits. Implementing fmt.Formatter avoids changing
// every %d and %.2f catalogue entry to accept a preformatted string.
type localNumber struct {
	locale string
	value  any
}

func (n localNumber) Format(state fmt.State, verb rune) {
	var spec strings.Builder
	spec.WriteByte('%')
	for _, flag := range "#0+- " {
		if state.Flag(int(flag)) {
			spec.WriteRune(flag)
		}
	}
	if width, ok := state.Width(); ok {
		spec.WriteString(strconv.Itoa(width))
	}
	if precision, ok := state.Precision(); ok {
		spec.WriteByte('.')
		spec.WriteString(strconv.Itoa(precision))
	}
	spec.WriteRune(verb)
	_, _ = io.WriteString(state, localizeNumber(n.locale, fmt.Sprintf(spec.String(), n.value)))
}

func localizeNumber(locale, raw string) string {
	f, ok := numberFormats[locale]
	if !ok {
		return raw
	}

	sign := ""
	if strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "+") {
		sign, raw = raw[:1], raw[1:]
	}

	integer, fraction, found := strings.Cut(raw, ".")
	if len(integer) > 3 {
		first := len(integer) % 3
		if first == 0 {
			first = 3
		}
		var grouped strings.Builder
		grouped.WriteString(integer[:first])
		for i := first; i < len(integer); i += 3 {
			grouped.WriteString(f.group)
			grouped.WriteString(integer[i : i+3])
		}
		integer = grouped.String()
	}
	if found {
		return sign + integer + f.decimal + fraction
	}
	return sign + integer
}
