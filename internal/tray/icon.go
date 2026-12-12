package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
)

// BuildIcon generates a sharp zero-border Reapers Arsenal tactical icon (32x32).
// Returns ICO-wrapped PNG on Windows and raw PNG on macOS/Linux.
func BuildIcon() []byte {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	canvas := color.RGBA{0x11, 0x15, 0x18, 0xff}     // #111518
	darkOrange := color.RGBA{0x2d, 0x0e, 0x04, 0xff} // #2d0e04
	orange := color.RGBA{0xff, 0x47, 0x00, 0xff}     // #ff4700
	ivory := color.RGBA{0xfa, 0xfa, 0xe5, 0xff}      // #fafae5

	// Fill canvas
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetRGBA(x, y, canvas)
		}
	}
	// Outer dark-orange tactical frame (2px border)
	for y := 2; y < size-2; y++ {
		for x := 2; x < size-2; x++ {
			if x < 5 || x >= size-5 || y < 5 || y >= size-5 {
				img.SetRGBA(x, y, darkOrange)
			}
		}
	}
	// 1px primary orange perimeter accent
	for i := 1; i < size-1; i++ {
		img.SetRGBA(i, 1, orange)
		img.SetRGBA(i, size-2, orange)
		img.SetRGBA(1, i, orange)
		img.SetRGBA(size-2, i, orange)
	}
	// Center orange geometric diamond + ivory core
	cx, cy := size/2, size/2
	for y := 6; y < size-6; y++ {
		for x := 6; x < size-6; x++ {
			dx := x - cx
			if dx < 0 {
				dx = -dx
			}
			dy := y - cy
			if dy < 0 {
				dy = -dy
			}
			dist := dx + dy
			if dist <= 3 {
				img.SetRGBA(x, y, ivory)
			} else if dist <= 8 {
				img.SetRGBA(x, y, orange)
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
