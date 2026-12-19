package reports_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/reports"
)

func TestPublicDemo(t *testing.T) {
	t.Parallel()

	const path = "../../demo/index.html"
	var rendered bytes.Buffer
	if err := reports.RenderPublicDemoForTest(&rendered, os.DirFS("../../demo/art")); err != nil {
		t.Fatal(err)
	}
	var cleaned bytes.Buffer
	for line := range bytes.SplitSeq(bytes.TrimSpace(rendered.Bytes()), []byte("\n")) {
		cleaned.Write(bytes.TrimRight(line, " \t"))
		cleaned.WriteByte('\n')
	}
	if os.Getenv("UPDATE_PUBLIC_DEMO") == "1" {
		if err := os.WriteFile(path, cleaned.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	checkedIn, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(checkedIn, cleaned.Bytes()) {
		t.Fatal("demo is stale. Regenerate from the repository root with UPDATE_PUBLIC_DEMO=1 go test -run '^TestPublicDemo$' ./internal/reports")
	}
}
