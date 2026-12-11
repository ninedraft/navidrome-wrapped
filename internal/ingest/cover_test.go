package ingest

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"testing"
)

func TestNormalizeCover(t *testing.T) {
	t.Parallel()

	const marker = "source metadata"
	var jpegFile bytes.Buffer
	if err := jpeg.Encode(&jpegFile, image.NewGray(image.Rect(0, 0, 4, 2)), nil); err != nil {
		t.Fatal(err)
	}
	jpegWithMetadata := []byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(marker) + 2)}
	jpegWithMetadata = append(jpegWithMetadata, marker...)
	jpegWithMetadata = append(jpegWithMetadata, jpegFile.Bytes()[2:]...)
	jpegWithMetadata = append(jpegWithMetadata, marker...)

	noisy := image.NewNRGBA(image.Rect(0, 0, 512, 256))
	random := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < len(noisy.Pix); i += 4 {
		pixel := random.Uint32()
		noisy.Pix[i] = byte(pixel)
		noisy.Pix[i+1] = byte(pixel >> 8)
		noisy.Pix[i+2] = byte(pixel >> 16)
		noisy.Pix[i+3] = 255
	}
	pngFile := encodeTestPNG(t, noisy)
	if len(pngFile) <= maxCoverOutputBytes || len(pngFile) >= maxCoverInputBytes {
		t.Fatalf("PNG fixture has %d bytes, want a valid input needing resize", len(pngFile))
	}
	lossyWebP, err := os.ReadFile("testdata/lossy-resize.webp")
	if err != nil {
		t.Fatal(err)
	}
	// A lossless 2×1 WebP with alpha values 128 and 0.
	losslessWebP, err := base64.StdEncoding.DecodeString("UklGRhwAAABXRUJQVlA4TBAAAAAvAQAAEA8Q8x8DGIyM6H8A")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mimeType string
		data           []byte
		size           image.Point
		alpha          uint8
	}{
		{"JPEG with metadata and trailing data", "image/jpeg", jpegWithMetadata, image.Pt(4, 2), 255},
		{"PNG requiring resize", "image/png", pngFile, image.Pt(256, 128), 255},
		{"lossy WebP requiring resize", "image/png", lossyWebP, image.Pt(256, 129), 255},
		{"lossless WebP with alpha and trailing data", "image/png", append(losslessWebP, marker...), image.Pt(2, 1), 128},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cover := normalizeCover(base64.StdEncoding.EncodeToString(tc.data))
			if cover == nil || cover.mimeType != tc.mimeType {
				t.Fatalf("expected a normalized %s cover", tc.mimeType)
			}
			if len(cover.data) > maxCoverOutputBytes || bytes.Contains(cover.data, []byte(marker)) {
				t.Fatal("normalized cover exceeds the size limit or contains source metadata")
			}
			decoded, format, err := image.Decode(bytes.NewReader(cover.data))
			if err != nil {
				t.Fatal(err)
			}
			if "image/"+format != tc.mimeType || decoded.Bounds().Size() != tc.size {
				t.Fatalf("normalized format and size = %s %v, want %s %v", format, decoded.Bounds().Size(), tc.mimeType, tc.size)
			}
			if _, _, _, alpha := decoded.At(0, 0).RGBA(); uint8(alpha>>8) != tc.alpha {
				t.Fatalf("normalized alpha = %d, want %d", alpha>>8, tc.alpha)
			}
		})
	}
}

func TestNormalizeCoverOmissions(t *testing.T) {
	t.Parallel()

	smallImage := image.NewGray(image.Rect(0, 0, 4, 2))
	pngFile := encodeTestPNG(t, smallImage)
	atLimit := make([]byte, maxCoverInputBytes)
	copy(atLimit, pngFile)
	var gifFile bytes.Buffer
	if err := gif.Encode(&gifFile, smallImage, nil); err != nil {
		t.Fatal(err)
	}
	encode := base64.StdEncoding.EncodeToString
	for name, input := range map[string]string{
		"malformed base64": "#!",
		"unsupported GIF":  encode(gifFile.Bytes()),
		"truncated PNG":    encode(pngFile[:len(pngFile)-12]),
		"exactly 1 MiB":    encode(atLimit),
		"oversized width":  encode(encodeTestPNG(t, image.NewGray(image.Rect(0, 0, maxCoverSide+1, 1)))),
		"oversized height": encode(encodeTestPNG(t, image.NewGray(image.Rect(0, 0, 1, maxCoverSide+1)))),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if cover := normalizeCover(input); cover != nil {
				t.Fatal("invalid cover was accepted")
			}
		})
	}
}

func encodeTestPNG(t *testing.T, source image.Image) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, source); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
