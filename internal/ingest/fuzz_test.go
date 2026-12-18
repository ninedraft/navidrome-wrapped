package ingest_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
)

func FuzzUploadValidation(f *testing.F) {
	for _, seed := range []string{
		validUpload, emptyUpload, `{"report":`, `null`, `[]`, emptyUpload + emptyUpload,
		strings.Replace(emptyUpload, `"year":2026`, `"year":2026,"year":2026`, 1),
		strings.Replace(emptyUpload, `"year":2026`, `"year":2026,"unexpected":true`, 1),
		strings.Replace(validUpload, "2026-01-03T19:00:00Z", "2026-12-01T00:00:00+02:00", 1),
	} {
		f.Add(seed)
	}

	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 16<<10 {
			t.Skip()
		}
		if ingest.ValidateUploadForTest([]byte(input), now) != nil {
			return
		}
		if !strings.HasPrefix(strings.TrimSpace(input), "{") {
			t.Fatal("accepted a non-object upload")
		}
		if ingest.ValidateUploadForTest([]byte(input+" {}"), now) == nil {
			t.Fatal("accepted a second JSON object")
		}
	})
}

func FuzzNormalizeCover(f *testing.F) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNgAAAAAgABSK+kcQAAAABJRU5ErkJggg=="
	const webp = "UklGRhwAAABXRUJQVlA4TBAAAAAvAQAAEA8Q8x8DGIyM6H8A"
	var jpegFile bytes.Buffer
	if err := jpeg.Encode(&jpegFile, image.NewGray(image.Rect(0, 0, 4, 2)), nil); err != nil {
		f.Fatal(err)
	}
	f.Add(jpegFile.Bytes(), true)
	for _, fixture := range []string{png, webp} {
		raw, err := base64.StdEncoding.DecodeString(fixture)
		if err != nil {
			f.Fatal(err)
		}
		if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
			f.Fatalf("invalid cover seed: %v", err)
		}
		f.Add(raw, true)
		f.Add(raw[:len(raw)-12], true)
	}
	f.Add([]byte(png+"\r\n"), false)
	f.Add([]byte("#!"), false)

	f.Fuzz(func(t *testing.T, input []byte, encode bool) {
		if len(input) > 64<<10 {
			t.Skip()
		}
		encoded := string(input)
		if encode {
			encoded = base64.StdEncoding.EncodeToString(input)
		}
		data, mimeType := ingest.NormalizeCoverForTest(encoded)
		if data == nil {
			return
		}
		if len(data) > 128<<10 || (mimeType != "image/jpeg" && mimeType != "image/png") {
			t.Fatalf("normalized cover is %d bytes with type %q", len(data), mimeType)
		}
		decoded, format, err := image.Decode(bytes.NewReader(data))
		if err != nil || mimeType != "image/"+format {
			t.Fatalf("normalized cover has type %q but decodes as %q: %v", mimeType, format, err)
		}
		size := decoded.Bounds().Size()
		if size.X < 1 || size.X > 2048 || size.Y < 1 || size.Y > 2048 {
			t.Fatalf("normalized cover has invalid dimensions %v", size)
		}
	})
}
