package harness

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"strings"
	"sync"

	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
)

// machine are the processor and the kernel of this computer, with what a screen shows for them in a test. No process can be told others, so they are
// taken out of the text of a screen and covered in its picture.
var machine = sync.OnceValue(func() map[string]string {
	words := map[string]string{proc.ReadHost().CPUModel: "A processor"}
	if kernel, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		words[strings.TrimSpace(string(kernel))] = "6.1"
	}
	delete(words, "")
	return words
})

// discreet is a line of a screen without the processor and the kernel.
func discreet(line string) string {
	for from, to := range machine() {
		line = strings.ReplaceAll(line, from, to)
	}
	return line
}

// covered is a picture of a screen in which the cells that hold the processor or the kernel are empty. lines are the rows as text, one character for
// each cell, and cell is the size of one.
func covered(picture image.Image, lines []string, cell image.Point) image.Image {
	var out draw.Image
	for y, line := range lines {
		for from := range machine() {
			for at := 0; ; {
				i := strings.Index(line[at:], from)
				if i < 0 {
					break
				}
				left := len([]rune(line[:at+i]))
				box := image.Rect(left*cell.X, y*cell.Y, (left+len([]rune(from)))*cell.X, (y+1)*cell.Y).Add(picture.Bounds().Min)
				if out == nil {
					out = image.NewRGBA(picture.Bounds())
					draw.Draw(out, out.Bounds(), picture, picture.Bounds().Min, draw.Src)
				}
				// The corner of a cell is what stands behind its character.
				var behind color.Color = picture.At(box.Min.X, box.Min.Y)
				draw.Draw(out, box, image.NewUniform(behind), image.Point{}, draw.Src)
				at += i + len(from)
			}
		}
	}
	if out == nil {
		return picture
	}
	return out
}
