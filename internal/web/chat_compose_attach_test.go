package web

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// composePDF is a PDF of n empty pages.
func composePDF(n int) []byte {
	var out bytes.Buffer
	var at []int
	object := func(body string) {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(at), body)
	}
	out.WriteString("%PDF-1.4\n")
	object("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", i+3)
	}
	object(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n))
	for range n {
		object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, o := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, xref)
	return out.Bytes()
}

// composeChips are the attachments as the page shows them.
const composeChips = `[...document.querySelectorAll('.pane.active .clips .clip1')].map(c => c.innerText)`

// composeLast is what the person said last, empty before the first message.
func (r *rig) composeLast(session string) *sessionsv1.Message {
	r.t.Helper()
	all := r.composeSaid(session)
	if len(all) == 0 {
		return &sessionsv1.Message{}
	}
	return all[len(all)-1]
}

func composeNames(all []*agentv1.Staged) (names []string) {
	for _, s := range all {
		names = append(names, s.GetName())
	}
	return names
}

// TestChatComposeAttachments drops a file and pastes an image into a conversation that has not started. Both reach the server and go with the
// message.
func TestChatComposeAttachments(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	notes := composeFile{"plan.md", "text/markdown", []byte("# The plan\n\nWater the leeks.\n")}
	r.composeGive("dragover", ".pane.active .talk", "", notes)
	r.See("Drop to attach")
	r.Shot("dropping")
	if !r.composeGive("drop", ".pane.active .talk", "", notes) {
		t.Fatal("The page left the dropped file to the browser, which would open it.")
	}
	r.Gone("Drop to attach")
	session := r.Session()
	r.Eventually("the file on the server", func() bool { return slices.Equal(composeNames(r.composeStaged(session)), []string{"plan.md"}) })
	r.Until("the focus in the field", `document.activeElement === `+message)
	r.composePaste("", composeFile{"image.png", "image/png", composePicture(320, 200)})
	r.Eventually("the image on the server", func() bool {
		all := r.composeStaged(session)
		return len(all) == 2 && all[1].GetKind() == "image" && all[1].GetWidth() == 320
	})
	r.Until("both, with a picture of the image", composeChips+`.length === 2 && document.querySelectorAll('.clips canvas').length === 1`)
	r.Type("Look at these")
	r.Shot("attached")
	r.Press("Enter")
	r.composeHolds("")
	r.Eventually("the message with both", func() bool {
		said := r.composeLast(session)
		return strings.Contains(said.GetText(), "Look at these") && strings.Contains(said.GetText(), "plan.md") && len(said.GetMedia()) == 1
	})
	r.Eventually("nothing attached any more", func() bool { return len(r.composeStaged(session)) == 0 })
	r.Until("no attachment on the page", composeChips+`.length === 0`)
	r.Eventually("the picture at the model", func() bool { return composeAsked(m, "image_url") })

	// Enter waits for a file that is still on its way.
	r.Idle(session)
	big := composeFile{"big.txt", "text/plain", bytes.Repeat([]byte("many words "), 100_000)}
	r.Type("Read it all")
	r.composeGive("drop", ".pane.active .talk", "", big)
	r.Press("Enter")
	r.Eventually("the message with the file", func() bool {
		said := r.composeLast(session)
		return strings.Contains(said.GetText(), "Read it all") && strings.Contains(said.GetText(), "big")
	})
}

// TestChatComposeEnterBeforeTheSession drops a file into a new conversation and presses Enter at once. The conversation starts, and the message goes
// once, with the file.
func TestChatComposeEnterBeforeTheSession(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Type("Read this first")
	r.composeGive("drop", ".pane.active .talk", "", composeFile{"first.txt", "text/plain", []byte("Leeks come first.")})
	r.Press("Enter")
	session := r.Session()
	r.Eventually("the message with the file", func() bool {
		said := r.composeLast(session).GetText()
		return strings.Contains(said, "Read this first") && strings.Contains(said, "first.txt")
	})
	r.composeHolds("")
	if n := len(r.composeSaid(session)); n != 1 {
		t.Errorf("The conversation has %d messages of the person, not one.", n)
	}
}

// TestChatComposeDetach takes attachments off by keyboard, one and all, and puts a reference in the text.
func TestChatComposeDetach(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Say("Say hello.")
	session := r.Session()
	r.Idle(session)
	// The file picker gives the page what was picked by this event.
	r.Eval(`(() => { const d = new DataTransfer(); for (const n of ['one.txt', 'two.txt', 'three.txt']) d.items.add(new File([n + ' has words'], n, { type: 'text/plain' }));
  const i = document.querySelector('.pane.active input[type=file]'); if (!i.multiple) throw new Error('one file only'); i.files = d.files; i.dispatchEvent(new Event('change', { bubbles: true })) })()`, nil)
	r.Eventually("three files", func() bool { return len(r.composeStaged(session)) == 3 })
	r.Until("three on the page", composeChips+`.length === 3`)
	r.ReachBack("Put two.txt in the text")
	r.Press("Enter")
	reference := r.composeStaged(session)[1].GetReference()
	r.Until("the reference in the field", `document.activeElement === `+message+` && `+message+`.value === `+quoted(reference+" "))
	r.Shot("files")
	r.ReachBack("Take off two.txt")
	r.Press("Enter")
	r.Eventually("two files", func() bool {
		return slices.Equal(composeNames(r.composeStaged(session)), []string{"one.txt", "three.txt"})
	})
	r.Until("no reference in the text", message+`.value.trim() === '' && document.activeElement === `+message)
	r.Clear()
	r.Press("Backspace")
	r.Eventually("the last one gone", func() bool { return slices.Equal(composeNames(r.composeStaged(session)), []string{"one.txt"}) })
	// One that was attached elsewhere shows here too.
	r.composeCall("plugins_agent", "AgentService", "Attach", "{ sessionId: "+quoted(session)+", data: new TextEncoder().encode('from elsewhere'), name: 'theirs.txt' }")
	r.See("theirs.txt")
	r.ReachBack("Take all off")
	r.Press("Enter")
	r.Eventually("none", func() bool { return len(r.composeStaged(session)) == 0 })
}

// TestChatComposePDF attaches a PDF and then other pages of it.
func TestChatComposePDF(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.composeGive("drop", ".pane.active .talk", "", composeFile{"paper.pdf", "application/pdf", composePDF(4)})
	session := r.Session()
	r.Eventually("the PDF on the server", func() bool { return len(r.composeStaged(session)) > 0 })
	if r.composeStaged(session)[0].GetDocument() == "" {
		t.Skipf("This computer has no program that draws the pages of a PDF, so the server attached its text: %s", r.composeStaged(session)[0].GetReference())
	}
	r.See("pages 1 to 4")
	r.ReachBack("Pages of paper.pdf")
	r.Press("Enter")
	r.Until("the field for the pages", `document.activeElement.getAttribute('aria-label') === 'Pages of paper.pdf'`)
	r.Shot("pdf")
	r.Type("2-3")
	r.Press("Enter")
	r.Eventually("two pages", func() bool {
		all := r.composeStaged(session)
		return len(all) == 2 && all[0].GetPage() == 2 && all[1].GetPage() == 3
	})
	r.See("pages 2 to 3")
	r.ReachBack("Pages of paper.pdf")
	r.Press("Enter")
	r.Allow("400")
	r.Type("40-50")
	r.Press("Enter")
	r.Until("the refusal beside the file", `document.querySelector('.clips .bad')?.innerText.length > 30`)
	r.Shot("pdf-refused")
	if len(r.composeStaged(session)) != 2 {
		t.Error("The pages that were there went with the refusal.")
	}
}

// TestChatComposeRefusedFile drops files the server or the browser cannot take. Each one says why and stays until it is dismissed.
func TestChatComposeRefusedFile(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Allow("400")
	r.composeGive("drop", ".pane.active .talk", "", composeFile{"empty.txt", "text/plain", nil}, composeFile{"broken.png", "image/png", []byte("no picture")})
	session := r.Session()
	r.Until("why the empty one failed", composeChips+`.some(c => c.includes('empty.txt') && c.includes('This file is empty'))`)
	r.Shot("refused-file")
	// What is no picture goes as a file, as the server decides from its bytes.
	r.Eventually("the other as a file", func() bool {
		all := r.composeStaged(session)
		return len(all) == 1 && all[0].GetKind() == "file"
	})
	r.ReachBack("Dismiss empty.txt")
	r.Press("Enter")
	r.Until("only the other", composeChips+`.length === 1`)
}

// TestChatComposePaths attaches files of the server's computer by their paths: typed in the form, dropped as text, and pasted.
func TestChatComposePaths(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Allow("404")
	folder := scratch(t)
	path := filepath.Join(folder, "My notes.txt")
	picture := filepath.Join(folder, "leek.png")
	for name, data := range map[string][]byte{path: []byte("Water the leeks."), picture: composePicture(64, 48)} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.Say("Say hello.")
	session := r.Session()
	r.Idle(session)
	r.Reach("Attach")
	r.Press("Enter")
	r.Until("the ways to attach", `document.activeElement.innerText.startsWith('Files of this computer')`)
	r.Shot("attach")
	r.Press("ArrowDown", "ArrowDown", "Enter")
	r.Until("the field for the path", `document.activeElement.labels?.[0]?.innerText.startsWith('A file on the server')`)
	r.Type(path + ".gone")
	r.Press("Enter")
	r.See("File does not exist")
	r.Shot("path-refused")
	r.Clear()
	r.Type(path)
	r.Press("Enter")
	r.Eventually("the file", func() bool { return slices.Equal(composeNames(r.composeStaged(session)), []string{"My notes.txt"}) })
	r.Until("the focus in the field", `document.activeElement === `+message)
	r.composeGive("drop", ".pane.active .composer .box", picture)
	r.Eventually("the picture", func() bool { return len(r.composeStaged(session)) == 2 })
	r.composeHolds("")
	r.composePaste(folder)
	r.Until("a reference to the folder", message+`.value.startsWith('@folder:')`)
	r.Shot("folder")
	r.Clear()
	r.composePaste(filepath.Join(folder, "nowhere.txt"))
	r.composeHolds(filepath.Join(folder, "nowhere.txt"))
	r.Clear()

	// Referring to it leaves the file where it is.
	r.Reach("Attach")
	r.Press("Enter", "ArrowDown", "ArrowDown", "Enter")
	r.Until("the field for the path", `document.activeElement.labels?.[0]?.innerText.startsWith('A file on the server')`)
	r.Type(path)
	r.Reach("Refer to the file")
	r.Press("Enter")
	r.Until("the reference", message+`.value.startsWith('@file:') && `+message+`.value.includes('My notes.txt')`)
	if len(r.composeStaged(session)) != 2 {
		t.Error("A reference attached the file.")
	}
}

// TestChatComposeClipboard reads an image from the clipboard with Alt+I, and says why where the browser does not allow it.
func TestChatComposeClipboard(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Eval(`Object.defineProperty(navigator.clipboard, 'read', { configurable: true, value: async () => { throw new DOMException('no', 'NotAllowedError') } })`, nil)
	r.Press("Alt+I")
	r.See("The browser did not let this page read the clipboard.")
	r.Shot("clipboard-refused")
	r.Eval(`(() => { const c = document.createElement('canvas'); c.width = 30; c.height = 20; c.getContext('2d').fillRect(0, 0, 30, 20);
  Object.defineProperty(navigator.clipboard, 'read', { configurable: true, value: async () => [new ClipboardItem({ 'image/png': new Promise(done => c.toBlob(done, 'image/png')) })] }) })()`, nil)
	r.Press("Alt+I")
	session := r.Session()
	r.Eventually("the image", func() bool {
		all := r.composeStaged(session)
		return len(all) == 1 && all[0].GetWidth() == 30
	})
	r.Gone("The browser did not let this page read the clipboard.")
}

// TestChatComposePastes folds a long paste, opens it, keeps it in a file, and sends it whole.
func TestChatComposePastes(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("line %d of the paste, with ünusual létters 🥬\tand a tab", i))
	}
	long := strings.Join(lines, "\n") + "\n"
	r.Type("Before ")
	r.composePaste(long)
	r.Until("a label", message+`.value.startsWith('Before [[ [41 lines') && `+message+`.value.length < 80`)
	r.Type(" after")
	r.Shot("folded")
	// A label goes as a whole: one Backspace into it takes all of it.
	r.Eval(message+`.setSelectionRange(`+message+`.value.length - 6, `+message+`.value.length - 6)`, nil)
	r.Press("Backspace")
	r.composeHolds("Before  after")
	r.Eval(message+`.setSelectionRange(7, 7)`, nil)
	r.composePaste(long)
	r.ReachBack("Open it")
	r.Press("Enter")
	r.composeHolds("Before " + long + " after")
	r.Clear()

	r.composePaste(long)
	r.Until("the label", message+`.value.startsWith('[[ ')`)
	r.Press("Enter")
	r.composeHolds("")
	session := r.Session()
	r.Eventually("the whole paste on the server, with its label", func() bool {
		said := r.composeSaid(session)
		return len(said) == 1 && strings.TrimSpace(said[0].GetText()) == strings.TrimSpace(long) && strings.HasPrefix(said[0].GetShown(), "[[ [41 lines")
	})
	r.Idle(session)

	r.composePaste(strings.Repeat("a long paste for a file ", 100))
	r.Until("the label", message+`.value.startsWith('[[ ')`)
	r.ReachBack("Keep it in a file")
	r.Press("Enter")
	r.Until("what stands for the file", `!`+message+`.value.startsWith('[[ [1 line') && `+message+`.value.length > 10`)
	r.Shot("kept-in-a-file")
	var placeholder string
	r.Eval(message+`.value`, &placeholder)
	at := strings.IndexByte(placeholder, '/')
	if at < 0 {
		t.Fatalf("The text %q names no file.", placeholder)
	}
	name := strings.FieldsFunc(placeholder[at:], func(c rune) bool { return c == ' ' || c == ']' || c == '`' || c == ')' })[0]
	if kept, err := os.ReadFile(name); err != nil || string(kept) != strings.Repeat("a long paste for a file ", 100) {
		t.Errorf("The file holds %d bytes of the paste (%v).", len(kept), err)
	}
}
