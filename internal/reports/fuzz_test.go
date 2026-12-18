package reports_test

import (
	"testing"
	"unicode"

	"github.com/ninedraft/navidrome-wrapped/internal/reports"
)

func FuzzCSVText(f *testing.F) {
	for _, seed := range []string{
		"", "=1+1", "  =1", "\u00a0+1", "\u3000@sum", "＝1", "＋1", "－1", "＠sum",
		"\ttab", "\rcarriage", "\nnewline", "\x00", "Normal, \"quoted\"\nline", "'=1", " safe",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 4<<10 {
			t.Skip()
		}
		want := input
		for _, first := range input {
			if unicode.Is(unicode.Zs, first) {
				continue
			}
			switch first {
			case '=', '+', '-', '@', '\t', '\r', '\n', '\x00', '＝', '＋', '－', '＠':
				want = "'" + input
			}
			break
		}
		if got := reports.CSVTextForTest(input); got != want {
			t.Fatalf("CSV escaping of %q = %q, want %q", input, got, want)
		}
	})
}
