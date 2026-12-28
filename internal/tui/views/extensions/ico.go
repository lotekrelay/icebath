package extensions

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"

	"golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff" // A picture format that widgets may send, in addition to the formats that kit.Picture reads
)

func init() {
	image.RegisterFormat("ico", "\x00\x00\x01\x00", decodeIcon, decodeIconConfig)
}

// errIcon reports an icon that cannot be read.
var errIcon = errors.New("not a readable icon")

// iconLimit is the maximum number of bytes to read from an icon.
const iconLimit = 16 << 20

// iconImage returns the bytes of the largest picture in an icon file.
func iconImage(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, iconLimit))
	if err != nil {
		return nil, err
	}
	if len(data) < 6 {
		return nil, errIcon
	}
	var best []byte
	most := 0
	for i := range int(binary.LittleEndian.Uint16(data[4:])) {
		at := 6 + 16*i
		if at+16 > len(data) {
			return nil, errIcon
		}
		entry := data[at : at+16]
		// A side of 256 pixels is stored as 0.
		wide, high := (int(entry[0])+255)%256+1, (int(entry[1])+255)%256+1
		size, from := int64(binary.LittleEndian.Uint32(entry[8:])), int64(binary.LittleEndian.Uint32(entry[12:]))
		if from+size > int64(len(data)) || wide*high <= most {
			continue
		}
		most, best = wide*high, data[from:from+size]
	}
	if best == nil {
		return nil, errIcon
	}
	return best, nil
}

// isPNG reports whether a picture in an icon is a PNG file. Any other picture is a bitmap without its file header.
func isPNG(data []byte) bool {
	return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
}

// iconBitmap describes a bitmap in an icon.
type iconBitmap struct {
	wide, high int
	bits       int
	file       []byte // The bitmap as a complete file
	mask       []byte // One bit per pixel, set when the pixel is transparent, in rows from the bottom up
}

// readBitmap reads a bitmap in an icon. The height in its header includes the mask rows.
func readBitmap(data []byte) (*iconBitmap, error) {
	const header = 40
	if len(data) < header || binary.LittleEndian.Uint32(data) != header {
		return nil, errIcon
	}
	b := &iconBitmap{
		wide: int(int32(binary.LittleEndian.Uint32(data[4:]))), high: int(int32(binary.LittleEndian.Uint32(data[8:]))) / 2,
		bits: int(binary.LittleEndian.Uint16(data[14:])),
	}
	if b.wide < 1 || b.high < 1 || b.wide > 1024 || b.high > 1024 {
		return nil, errIcon
	}
	colors := 0
	if b.bits <= 8 {
		if colors = int(binary.LittleEndian.Uint32(data[32:])); colors == 0 {
			colors = 1 << b.bits
		}
		if colors > 256 {
			return nil, errIcon
		}
	}
	pixels := header + 4*colors
	end := pixels + (b.wide*b.bits+31)/32*4*b.high
	if end > len(data) {
		return nil, errIcon
	}
	b.mask = data[end:]
	b.file = make([]byte, 14, 14+end)
	copy(b.file, "BM")
	binary.LittleEndian.PutUint32(b.file[2:], uint32(14+end))
	binary.LittleEndian.PutUint32(b.file[10:], uint32(14+pixels))
	b.file = append(b.file, data[:end]...)
	binary.LittleEndian.PutUint32(b.file[14+8:], uint32(b.high))
	return b, nil
}

// decodeIcon returns the largest picture in an icon file.
func decodeIcon(r io.Reader) (image.Image, error) {
	data, err := iconImage(r)
	if err != nil {
		return nil, err
	}
	if isPNG(data) {
		return png.Decode(bytes.NewReader(data))
	}
	b, err := readBitmap(data)
	if err != nil {
		return nil, err
	}
	img, err := bmp.Decode(bytes.NewReader(b.file))
	if err != nil {
		return nil, err
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.wide, b.high))
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	if b.bits == 32 {
		// The fourth byte of each pixel is its opacity, which the bitmap decoder ignores.
		pixels := b.file[len(b.file)-4*b.wide*b.high:]
		seen := false
		for i := 3; i < len(pixels); i += 4 {
			seen = seen || pixels[i] != 0
		}
		if seen {
			for y := range b.high {
				for x := range b.wide {
					p := pixels[4*((b.high-1-y)*b.wide+x):]
					out.SetNRGBA(x, y, color.NRGBA{R: p[2], G: p[1], B: p[0], A: p[3]})
				}
			}
			return out, nil
		}
	}
	stride := (b.wide + 31) / 32 * 4
	for y := range b.high {
		for x := range b.wide {
			at := (b.high-1-y)*stride + x/8
			if at < len(b.mask) && b.mask[at]&(0x80>>(x%8)) != 0 {
				out.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	return out, nil
}

// decodeIconConfig returns the size of the picture that decodeIcon returns.
func decodeIconConfig(r io.Reader) (image.Config, error) {
	data, err := iconImage(r)
	if err != nil {
		return image.Config{}, err
	}
	if isPNG(data) {
		return png.DecodeConfig(bytes.NewReader(data))
	}
	b, err := readBitmap(data)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: b.wide, Height: b.high}, nil
}
