package ingest

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/ninedraft/navidrome-wrapped/internal/protocol"
	_ "golang.org/x/image/webp"
)

const (
	maxCoverOutputBytes = 128 << 10
	maxCoverSide        = 2048
)

type normalizedCover struct {
	data     []byte
	mimeType string
}

func normalizeCover(encoded string) *normalizedCover {
	encoded = strings.ReplaceAll(strings.ReplaceAll(encoded, "\r", ""), "\n", "")
	if len(encoded) > base64.StdEncoding.EncodedLen(protocol.MaxCoverBytes-1) {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) >= protocol.MaxCoverBytes {
		return nil
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") ||
		config.Width < 1 || config.Width > maxCoverSide || config.Height < 1 || config.Height > maxCoverSide {
		return nil
	}
	if format == "webp" {
		// The VP8X feature byte immediately follows the 20-byte RIFF and chunk headers.
		const animationFlag = 1 << 1
		if string(raw[12:16]) == "VP8X" && raw[20]&animationFlag != 0 {
			return nil
		}
		format = "png"
	}
	source, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || source.Bounds().Size() != image.Pt(config.Width, config.Height) {
		return nil
	}

	current := source
	longSide := max(config.Width, config.Height)
	for {
		var data bytes.Buffer
		switch format {
		case "jpeg":
			err = jpeg.Encode(&data, current, nil)
		case "png":
			err = png.Encode(&data, current)
		}
		if err != nil {
			return nil
		}
		if data.Len() <= maxCoverOutputBytes {
			return &normalizedCover{data: data.Bytes(), mimeType: "image/" + format}
		}
		if longSide == 1 {
			return nil
		}
		longSide /= 2
		current = resizeCover(source, longSide)
	}
}

func resizeCover(source image.Image, longSide int) image.Image {
	bounds := source.Bounds()
	sourceLongSide := max(bounds.Dx(), bounds.Dy())
	width := max(1, (bounds.Dx()*longSide+sourceLongSide/2)/sourceLongSide)
	height := max(1, (bounds.Dy()*longSide+sourceLongSide/2)/sourceLongSide)
	resized := image.NewNRGBA(image.Rect(0, 0, width, height))
	// shortcut: nearest-neighbor sampling, upgrade if downscaled covers need smoother detail.
	for y := range height {
		sourceY := bounds.Min.Y + (2*y+1)*bounds.Dy()/(2*height)
		for x := range width {
			sourceX := bounds.Min.X + (2*x+1)*bounds.Dx()/(2*width)
			resized.Set(x, y, source.At(sourceX, sourceY))
		}
	}
	return resized
}
