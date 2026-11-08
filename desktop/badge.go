//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"unsafe"
)

//go:embed app.ico
var appIcoData []byte

// icoPNG returns the PNG stored in an .ico for one size.
func icoPNG(data []byte, size int) ([]byte, error) {
	if len(data) < 6 {
		return nil, errors.New("not an icon file")
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	for index := 0; index < count; index++ {
		entry := 6 + index*16
		if entry+16 > len(data) {
			break
		}
		if int(data[entry]) != size {
			continue
		}
		length := int(binary.LittleEndian.Uint32(data[entry+8:]))
		offset := int(binary.LittleEndian.Uint32(data[entry+12:]))
		if offset < 0 || length < 0 || offset+length > len(data) {
			break
		}
		return data[offset : offset+length], nil
	}
	return nil, errors.New("no icon of that size")
}

var (
	badgeRed   = color.NRGBA{R: 0xE5, G: 0x48, B: 0x4D, A: 0xFF}
	badgeAmber = color.NRGBA{R: 0xF5, G: 0x9E, B: 0x0B, A: 0xFF}
)

// badgedPNG draws the red alert dot on an icon's lower right.
func badgedPNG(source []byte) ([]byte, error) { return dotPNG(source, badgeRed) }

// dotPNG draws a dot of the given color on an icon's lower right, with a clear
// ring so it stands out on any taskbar color.
func dotPNG(source []byte, dot color.NRGBA) ([]byte, error) {
	decoded, err := png.Decode(bytes.NewReader(source))
	if err != nil {
		return nil, err
	}
	bounds := decoded.Bounds()
	canvas := image.NewNRGBA(bounds)
	draw.Draw(canvas, bounds, decoded, bounds.Min, draw.Src)
	size := bounds.Dx()
	center := float64(size) * 0.72
	outer, inner := float64(size)*0.28, float64(size)*0.22
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)+0.5-center, float64(y)+0.5-center
			switch distance := dx*dx + dy*dy; {
			case distance <= inner*inner:
				canvas.SetNRGBA(bounds.Min.X+x, bounds.Min.Y+y, dot)
			case distance <= outer*outer:
				canvas.SetNRGBA(bounds.Min.X+x, bounds.Min.Y+y, color.NRGBA{})
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// loadBadgedIcon makes the tray icon for "something needs a look". Zero means it
// could not, and the tooltip still says so.
func loadBadgedIcon() uintptr { return loadDotIcon(badgeRed) }

// loadDotIcon makes the tray icon with a dot of one color.
func loadDotIcon(dot color.NRGBA) uintptr {
	const size = 32
	source, err := icoPNG(appIcoData, size)
	if err != nil {
		logf("tray badge: %v", err)
		return 0
	}
	data, err := dotPNG(source, dot)
	if err != nil {
		logf("tray badge: %v", err)
		return 0
	}
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x00030000, size, size, 0)
	return icon
}
