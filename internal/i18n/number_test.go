package i18n

import "testing"

func TestSwedishNumbersUseCommaAndSpace(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"integer", Integer("sv", 1234567), "1 234 567"},
		{"negative integer", Integer("sv", -1234), "-1 234"},
		{"decimal", Decimal("sv", 1234.5, 2), "1 234,50"},
		{"English groups with a comma", Decimal("en", 1234.5, 2), "1,234.50"},
		{"English integer", Integer("en", 2153), "2,153"},
		{"English catalogue arguments", Sprintf("en", "%d puzzles · %.2f", 1892, 3.5), "1,892 puzzles · 3.50"},
		{"catalogue arguments", Sprintf("sv", "%d pussel · %.2f", 1892, 3.5), "1 892 pussel · 3,50"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// A gap that is not nothing never prints as nothing.
func TestGapIsNeverZeroForADifference(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		locale string
		value  float64
		want   string
	}{
		{"en", 0.0024, "<0.01"},
		{"sv", 0.0024, "<0,01"},
		{"en", 0.005, "0.01"},
		{"en", 0.25, "0.25"},
		// Nothing is still nothing: a caller with no gap to show has
		// asked for a zero.
		{"en", 0, "0.00"},
	} {
		if got := Gap(tt.locale, tt.value, 2); got != tt.want {
			t.Errorf("Gap(%s, %v) = %q, want %q", tt.locale, tt.value, got, tt.want)
		}
	}
}
