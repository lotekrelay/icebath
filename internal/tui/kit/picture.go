package kit

import (
	"bytes"
	"image"
	_ "image/gif"  // The picture formats that a server sends
	_ "image/jpeg" //
	_ "image/png"  //

	_ "golang.org/x/image/webp" //

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/style"
)

// Picture shows a picture that a server sent as a PNG, JPEG, GIF or WebP file. The label describes the picture, and is shown
// instead of it if the picture cannot be decoded.
func Picture(data []byte, label string, look style.Style) element.Node {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Quiet(or(label, T("This picture cannot be shown.")))
	}
	return component.Image(component.ImageProps{
		Props: component.Props{Label: label, Style: look}, Source: img, Fit: graphics.FitContain,
	})
}
