package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
)

type chilliRect struct{ x, y, w, h int }

// chilli mirrors dashboard/static/logo.svg (16x16 grid), drawn at 2x scale.
var chilliLayers = []struct {
	c     color.RGBA
	rects []chilliRect
}{
	{color.RGBA{0x6e, 0xa8, 0x6d, 0xff}, []chilliRect{{13, 1, 2, 1}, {12, 2, 1, 2}}},
	{color.RGBA{0x3d, 0x75, 0x45, 0xff}, []chilliRect{{10, 3, 2, 1}, {13, 3, 1, 1}, {9, 4, 2, 1}, {12, 4, 2, 1}}},
	{color.RGBA{0xff, 0x47, 0x00, 0xff}, []chilliRect{{11, 4, 1, 1}, {9, 5, 5, 1}, {8, 6, 7, 2}, {7, 8, 7, 1}, {6, 9, 8, 1}, {5, 10, 8, 1}, {4, 11, 8, 1}, {2, 12, 9, 1}, {1, 13, 8, 1}, {2, 14, 4, 1}}},
	{color.RGBA{0xc4, 0x36, 0x00, 0xff}, []chilliRect{{14, 6, 1, 2}, {13, 8, 1, 2}, {12, 10, 1, 1}, {10, 11, 2, 1}, {8, 12, 3, 1}, {6, 13, 3, 1}, {4, 14, 2, 1}}},
	{color.RGBA{0xff, 0x62, 0x26, 0xff}, []chilliRect{{10, 5, 1, 1}, {9, 6, 1, 2}, {8, 8, 1, 1}}},
}

// BuildIcon generates the Ghost Reaper chilli icon (32x32, transparent background).
// Returns ICO-wrapped PNG on Windows and raw PNG on macOS/Linux.
func BuildIcon() []byte {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for _, l := range chilliLayers {
		for _, r := range l.rects {
			for y := r.y * 2; y < (r.y+r.h)*2; y++ {
				for x := r.x * 2; x < (r.x+r.w)*2; x++ {
					img.SetRGBA(x, y, l.c)
				}
			}
		}
	}
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()

	if runtime.GOOS != "windows" {
		return pngBytes
	}

	// Wrap PNG inside a standard Windows ICO header (22 bytes + PNG payload).
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0))             // Reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))             // Type: ICO
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))             // Image count
	ico.WriteByte(size)                                                // Width
	ico.WriteByte(size)                                                // Height
	ico.WriteByte(0)                                                   // Color palette
	ico.WriteByte(0)                                                   // Reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))             // Color planes
	_ = binary.Write(&ico, binary.LittleEndian, uint16(32))            // Bits per pixel
	_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngBytes))) // Data size
	_ = binary.Write(&ico, binary.LittleEndian, uint32(22))            // Data offset
	ico.Write(pngBytes)
	return ico.Bytes()
}
