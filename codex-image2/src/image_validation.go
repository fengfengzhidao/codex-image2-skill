package main

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"
)

// Check dimensions before allocating pixels, then decode the entire file.
// A valid MIME signature alone does not rule out a truncated response.
func validateImage(data []byte) (string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
		return "", errors.New("expected a valid PNG, JPEG or WebP image")
	}
	const maxPixels = 64 * 1024 * 1024
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return "", errors.New("invalid image dimensions or image exceeds 64 megapixel limit")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return "", errors.New("corrupt or incomplete image data")
	}
	return "image/" + format, nil
}
