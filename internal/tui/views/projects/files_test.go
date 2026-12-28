package projects

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/style"
)

func TestFiles(t *testing.T) {
	w := start(t, wide)
	folder := repo(t)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "dot.png"), picture.String())
	put(t, filepath.Join(folder, "raw.bin"), "\x00\x01\x02binary")
	put(t, filepath.Join(folder, "big.log"), strings.Repeat("This long log repeats the same line.\n", 40_000))
	w.env.Folder = folder
	w.open("files", "")
	w.see("main.go")
	w.see("Choose a file")
	w.print("A folder's files")

	// A folder loads when it is opened, and a file shows beside the tree.
	w.pick("docs/", 38)
	w.pick("guide.md", 38)
	w.see("Read this first.")
	w.pick("main.go", 38)
	w.see("println(\"hello\")")
	w.print("A file with syntax colors")
	w.pick("raw.bin", 38)
	w.see("This is not a text file")
	w.see("00 01 02 62")
	w.pick("dot.png", 38)
	w.see("dot.png · ")
	w.pick("big.log", 38)
	w.see("Showing the first")
	w.print("The first part of a long file")
	w.button("Show more")
	w.gone("Showing the first")

	// Somebody else changes a file while it is open in the editor.
	w.pick("main.go", 38)
	w.see("println(\"hello\")")
	w.button("Edit")
	w.see("Ctrl+G")
	w.Press("ctrl+home")
	w.Type("// Hello says hello.\n")
	w.see("Unsaved changes")
	w.print("The editor")
	w.Press("ctrl+s")
	w.see("Saved")
	w.until("the saved file on the disk", func() bool {
		data, _ := os.ReadFile(filepath.Join(folder, "main.go"))
		return strings.HasPrefix(string(data), "// Hello says hello.\npackage main\n")
	})
	put(t, filepath.Join(folder, "main.go"), "package other\n")
	w.Type("// Twice.\n")
	w.see("Unsaved changes")
	w.Press("ctrl+s")
	w.see("Replace the file")
	w.Press("n")
	w.gone("Replace the file")
	w.button("Close")
	w.see("main.go *")
	w.button("Edit")
	w.see("your earlier changes")
	w.button("Discard changes")
	w.see("Discard your changes")
	w.Press("y")
	w.see("package other")

	// A new file can be saved and renamed.
	w.button("New file")
	w.see("The file goes into")
	w.Type("todo.txt")
	w.button("Start writing")
	w.see("New file")
	w.see("File content")
	w.Type("Buy milk.")
	w.see("Unsaved changes")
	w.button("Save")
	w.see("· Saved")
	w.button("Close")
	w.see("Buy milk.")
	w.pick("todo.txt", 38)
	w.button("Rename")
	w.see("New name")
	w.instead("shopping.txt")
	w.button("Rename")
	w.gone("New name")
	w.see("shopping.txt")
	w.pick("shopping.txt", 38)
	w.button("About")
	w.see("Change stamp")
	w.print("About a file")
	w.Press("esc")

	// The changes page compares the folder with the last commit.
	w.button("Changes")
	w.see("Everything since the last commit")
	w.see("shopping.txt")
	w.print("The changes")
	w.button("Switch comparison")
	w.see("Unstaged changes")
	w.button("Switch comparison")
	w.see("There are no changes to show.")
	w.Act(func() { w.env.Back() })

	// The hidden names can change, and "Up" opens the parent folder.
	w.button("Names to hide")
	w.see("Separate the names")
	w.instead("docs")
	w.button("Save")
	w.see(".git/")
	w.gone("docs/")
	w.button("Up")
	w.see(filepath.Base(folder) + "/")
}

func TestFilesOfSession(t *testing.T) {
	w := start(t, style.Size{W: 80, H: 24})
	folder, other := repo(t), repo(t)
	const id = "20260101_100000_cccccc"
	w.talk(id, "Files", folder, time.Now().Add(-time.Minute))
	put(t, filepath.Join(folder, "main.go"), "package main\n\nfunc main() {}\n")
	put(t, filepath.Join(other, "go.mod"), "module example.com/other\n")
	w.chat(id, folder)
	w.open("files", "docs/guide.md")
	w.see("Read this first.")
	w.print("A session's file in a small window")
	w.button("Changes")
	w.see("func main() {}")
	w.print("Changes in the session's folder")
	w.Act(func() { w.env.Back() })
	w.open("files", other)
	w.see(filepath.Base(other) + " · main")
	w.button("Changes")
	w.see("example.com/other")
	w.open("files", filepath.Join(folder, "nothing.txt"))
	w.see("could not be loaded")
	w.print("A path that does not exist")
}
