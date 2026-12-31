package harness

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

// TestTheMachineIsCovered draws the processor and the kernel as a screen would, and looks at the text and at the picture.
func TestTheMachineIsCovered(t *testing.T) {
	if len(machine()) != 2 {
		t.Fatal("The processor or the kernel of this computer is not known, so this shows nothing.")
	}
	for name := range machine() {
		line := "│ " + name + " here"
		if text := discreet(line); strings.Contains(text, name) || !strings.HasSuffix(text, " here") {
			t.Error("The text of a screen holds the processor or the kernel.")
		}
		wide := len([]rune(line))
		picture := image.NewRGBA(image.Rect(0, 0, wide*10, 40))
		ink := color.RGBA{R: 200, A: 255}
		for x := range wide {
			picture.Set(x*10+5, 30, ink)
		}
		out := covered(picture, []string{"", line}, image.Pt(10, 20))
		for x, c := range []rune(line) {
			hidden := x >= 2 && x < 2+len([]rune(name))
			if seen := out.At(x*10+5, 30) == color.Color(ink); seen == hidden {
				t.Fatalf("Cell %d (%q) is covered: %v.", x, c, !seen)
			}
		}
	}
}
