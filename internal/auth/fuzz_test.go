package auth_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
)

func FuzzLocalReport(f *testing.F) {
	for _, seed := range []string{
		"", "/wrapped/listener/2026", "//elsewhere.example", "https://elsewhere.example",
		"/wrapped/%2e%2e/example", "/wrapped/a/b?c", "/wrapped/a/../b", "/wrapped/a/b\\c",
	} {
		f.Add(seed)
	}

	origin := url.URL{Scheme: "https", Host: "wrapped.example", Path: "/login"}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 4<<10 {
			t.Skip()
		}
		destination := auth.LocalReportForTest(input)
		if destination == "/" {
			return
		}
		target, err := origin.Parse(destination)
		if err != nil {
			t.Fatalf("cannot resolve redirect %q: %v", destination, err)
		}
		if target.Path != input || target.Scheme != origin.Scheme || target.Host != origin.Host ||
			!strings.HasPrefix(target.Path, "/wrapped/") {
			t.Fatalf("unexpected report redirect %q resolved to %q", destination, target)
		}
	})
}
