package ingest

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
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
	for _, tc := range []struct {
		name, mimeType string
		data           []byte
		size           image.Point
	}{
		{"JPEG with metadata and trailing data", "image/jpeg", jpegWithMetadata, image.Pt(4, 2)},
		{"PNG requiring resize", "image/png", pngFile, image.Pt(256, 128)},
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
			config, _, err := image.DecodeConfig(bytes.NewReader(cover.data))
			if err != nil || image.Pt(config.Width, config.Height) != tc.size {
				t.Fatalf("normalized dimensions = %dx%d, err = %v, want %v", config.Width, config.Height, err, tc.size)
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
