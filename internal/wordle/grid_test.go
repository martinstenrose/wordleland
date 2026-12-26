package wordle

import "testing"

// A grid given on its own is every line a row, in squares or in the
// letters they are stored as, and nothing else on any line.
func TestReadGridTakesSquaresOrLettersAndNothingElse(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, text string
		want       Grid
		ok         bool
	}{
		{"squares", "⬜🟨⬜⬜🟨\n🟩🟩⬜🟨⬜\n🟩🟩🟩🟩🟩", "nynny/ggnyn/ggggg", true},
		{"dark theme and high contrast", "⬛🟦⬛⬛⬛\n🟧🟧🟧🟧🟧", "nynnn/ggggg", true},
		{"letters in either case", "nynny\nGGNYN\nggggg", "nynny/ggnyn/ggggg", true},
		{"blank lines and spacing between squares", "\n\n⬜ 🟨 ⬜ ⬜ 🟨\n\n  🟩🟩🟩🟩🟩  \n", "nynny/ggggg", true},
		{"squares and letters mixed across rows", "⬜🟨⬜⬜🟨\nggggg", "nynny/ggggg", true},
		{"nothing", "  \n ", "", false},
		{"a word after the squares", "🟩🟩🟩🟩🟩 phew", "", false},
		{"four squares", "🟩🟩🟩🟩", "", false},
		{"six letters", "gggggg", "", false},
		{"other letters", "hello", "", false},
		{"a share's header", "Wordle 2 016 5/6*", "", false},
	} {
		got, ok := ReadGrid(tc.text)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: ReadGrid = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// A share whose grid Parse dropped still has its squares in the text,
// which is how a caller tells it from a share that came with none.
func TestHasSquares(t *testing.T) {
	t.Parallel()

	if !HasSquares("Wordle 2 016 5/6*\n\n⬜🟨⬜⬜🟨") {
		t.Error("a share with a row of squares is said to have none")
	}
	if HasSquares("Wordle 2 016 5/6* 🥲") {
		t.Error("a share with no squares is said to have some")
	}
}
