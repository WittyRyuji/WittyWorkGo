package provider

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
)

func TestP42ImageEstimate(t *testing.T) {
	for _, width := range []int{100, 512, 513, 1024, 1800} {
		img := image.NewGray(image.Rect(0, 0, width, 511))
		var buf bytes.Buffer
		if e := png.Encode(&buf, img); e != nil {
			t.Fatal(e)
		}
		want := ((width + 511) / 512) * 512
		for _, p := range []*ImagePart{{Data: buf.Bytes()}, {DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}} {
			if got := EstimateImageTokens(p); got != want {
				t.Fatal(width, want, got)
			}
		}
	}
	if EstimateImageTokens(&ImagePart{Data: []byte("unknown")}) != 512 {
		t.Fatal("lost unknown fallback")
	}
}
