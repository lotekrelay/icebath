package kanban

import (
	"context"
	"testing"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the page that was opened last, like the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with the view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// open mounts the view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, arg string, size style.Size) window {
	t.Helper()
	env.Open("kanban", arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, advancing the view's clock.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button. It waits for the toasts to disappear first,
// because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	last := found[len(found)-1]
	// A long dialog scrolls, and its buttons are at the end.
	w.Act(func() { last.ScrollIntoView(style.AlignAuto) })
	w.Click(last)
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// list focuses the table with a label, like the Tab key does.
func (w window) list(label string) {
	w.t.Helper()
	for _, host := range w.Find(utility.Query{Label: label}) {
		if role := host.Role(); role == "listbox" || role == "grid" || role == "table" {
			w.Act(host.Focus)
			return
		}
	}
	w.t.Fatalf("there is no list %q\n%s", label, w.Screen().String())
}

// write types a text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	last := found[len(found)-1]
	w.Act(func() { last.ScrollIntoView(style.AlignAuto) })
	w.Click(last)
	w.Type(text)
}

// made saves a task without using the view.
func made(t *testing.T, env *kit.Env, title string, fill func(*kanbanv1.SaveRequest)) *kanbanv1.Row {
	t.Helper()
	request := &kanbanv1.SaveRequest{Title: &title}
	if fill != nil {
		fill(request)
	}
	answer, err := desk{env: env}.client().Save(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return answer.GetTask()
}

// read returns a task from the server.
func read(t *testing.T, env *kit.Env, id string) *kanbanv1.TaskResponse {
	t.Helper()
	answer, err := desk{env: env}.client().Task(context.Background(), &kanbanv1.TaskRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

var (
	wide   = style.Size{W: 100, H: 30}
	narrow = style.Size{W: 80, H: 24}
)

func TestBoard(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "", wide)
	w.see("New task")
	w.see("Triage 0")
	w.print()

	// The editor creates a task.
	w.Press("a")
	w.see("Describe the work")
	w.Press("ctrl+s")
	w.see("The task needs a title.")
	w.write("Title", "Paint the fence")
	w.write("Details", "Two coats of **green**.")
	w.write("Priority", "3")
	w.print()
	for _, tab := range []string{"Workspace", "Model", "Order", "Limits"} {
		w.tab(tab)
		w.print()
	}
	w.Press("ctrl+s")
	w.see("Setup")
	w.see("Two coats")
	w.print()
	env.Back()

	// The board updates when tasks are added.
	made(t, env, "Buy some brushes", nil)
	made(t, env, "Ask the neighbour which color they would like the fence to have", func(r *kanbanv1.SaveRequest) { r.Triage = true })
	w.see("Buy some brushes")
	w.see("Ask the neighbour")
	w.print()

	// The keys move between lanes, and they move the selected task.
	w.Press("right")
	w.Press("right")
	w.Press("right")
	w.print()
	w.Press("down")
	w.Press(">")
	w.see("Claim duration")
	w.Press("esc")
	w.Press("m")
	w.see("Claim it yourself")
	w.print()
	w.Press("esc")
}
