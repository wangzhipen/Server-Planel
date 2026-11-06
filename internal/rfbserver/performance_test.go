package rfbserver

import (
	"bufio"
	"image"
	"io"
	"testing"
)

// Full motion and an ordinary small desktop edit have very different costs.
// These isolate encoding; they do not measure delivered browser frames.
func BenchmarkDesktopEncode1080p(b *testing.B) {
	f := newFake(1920, 1080)
	f.paint(0, 0, 1920, 1080)
	frame, _ := f.Capture()
	for _, tc := range []struct {
		name string
		rect image.Rectangle
	}{
		{"full", image.Rect(0, 0, 1920, 1080)},
		{"small-edit", image.Rect(0, 0, 256, 64)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := bufio.NewWriterSize(io.Discard, 256<<10)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := writeUpdate(w, frame, nil, nil, []image.Rectangle{tc.rect}, serverFormat, true, 6); err != nil {
					b.Fatal(err)
				}
				if err := w.Flush(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
