// Command genicon draws the client's icon as a multi-size .ico. Run from
// desktop/ when it changes, then rebuild the resources: see build.sh.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

func roundedRect(x, y, left, top, right, bottom, radius float64) bool {
	if x < left || x > right || y < top || y > bottom {
		return false
	}
	cx := math.Max(left+radius, math.Min(right-radius, x))
	cy := math.Max(top+radius, math.Min(bottom-radius, y))
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= radius*radius
}

// draw renders the mark on a 24-unit grid, with 4x4 samples per pixel.
func draw(size int) *image.NRGBA {
	const samples = 4
	base := [3]float64{86, 127, 102}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := float64(size) / 24
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sum [3]float64
			hits := 0.0
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					x := (float64(px) + (float64(sx)+.5)/samples) / scale
					y := (float64(py) + (float64(sy)+.5)/samples) / scale
					if !roundedRect(x, y, 1, 1, 23, 23, 6) {
						continue
					}
					mix := 0.0
					if roundedRect(x, y, 5.5, 6.6, 18.5, 10.8, 1.3) {
						mix = 1
					} else if roundedRect(x, y, 5.5, 13.2, 18.5, 17.4, 1.3) {
						mix = .74
					}
					if math.Hypot(x-8, y-8.7) < 1 || math.Hypot(x-8, y-15.3) < 1 {
						mix = 0
					}
					for c := range sum {
						sum[c] += base[c] + (255-base[c])*mix
					}
					hits++
				}
			}
			if hits == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(sum[0] / hits), uint8(sum[1] / hits), uint8(sum[2] / hits), uint8(hits / (samples * samples) * 255)})
		}
	}
	return img
}

func main() {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 256}
	images := make([][]byte, len(sizes))
	for index, size := range sizes {
		var buffer bytes.Buffer
		if err := png.Encode(&buffer, draw(size)); err != nil {
			panic(err)
		}
		images[index] = buffer.Bytes()
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := uint32(6 + 16*len(sizes))
	for index, size := range sizes {
		edge := byte(size)
		if size >= 256 {
			edge = 0
		}
		out.Write([]byte{edge, edge, 0, 0})
		binary.Write(&out, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&out, binary.LittleEndian, [2]uint32{uint32(len(images[index])), offset})
		offset += uint32(len(images[index]))
	}
	for _, data := range images {
		out.Write(data)
	}
	if err := os.WriteFile(os.Args[1], out.Bytes(), 0o644); err != nil {
		panic(err)
	}
}
