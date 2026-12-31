package ground

import (
	"cmp"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// whereView is one quiet line: the folder, the branch, the worktree and the title of the next conversation. Each part that can be changed
// is a button.
var whereView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	picking, pick := state.UseState(c, false)
	begin := chat.Start.Get()
	place := usePlace(c)
	at, known := place.Value()
	folder := "..."
	switch {
	case place.Phase() == link.Broken:
		folder = cmp.Or(begin.Directory, "This folder") + ": " + link.Sentence(place.Err())
	case known:
		folder = cmp.Or(brief(tilde(at.folder, at.home)), "No folder")
	}
	line := func(size style.Size) element.Node {
		tight := size.W < tightLine
		var branch, tree element.Node
		if at.root != "" {
			if at.branch != "" {
				branch = ui.Quiet("on "+at.branch, ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: 28, Padding: style.XY(1, 0)})
			}
			tree = part(partProps{label: worktreeWords(begin, tight), title: "Worktree", content: worktreeChoice(chat.Start)}).Key("tree")
		}
		title := "Title: " + cmp.Or(begin.Title, "automatic")
		if tight {
			title = cmp.Or(begin.Title, "Title")
		}
		return component.Row(component.Props{MinWidth: style.Zero, AlignItems: style.Center},
			component.Button(component.ButtonProps{Label: folder, Material: style.Plain, Tooltip: cmp.Or(at.folder, "Change the folder"), Padding: bare, FlexShrink: style.On, MinWidth: 8, TextWrap: style.WrapTruncate, OnClick: click(func() { pick(true) })}),
			branch, tree, part(partProps{label: title, title: "Title", content: titleField(chat.Start)}).Key("title"))
	}
	return element.Fragment(
		component.Responsive(component.Props{Role: "group", Label: "Where the conversation starts", Height: 1, When: style.When{style.MaxHeight(14): {Display: style.DisplayNone}}, MinWidth: style.Zero, FlexShrink: style.Off}, line),
		picker(pickerProps{open: picking, close: func() { pick(false) }, start: at.folder, home: at.home, pick: func(folder string) {
			chat.Start.Update(func(s thread.Start) thread.Start { s.Directory = folder; return s })
		}}))
})

// bare takes the room around the label off a button that stands in a line of text.
var bare = style.Edges{Top: style.Zero, Right: style.Zero, Bottom: style.Zero, Left: style.Zero}

// tightLine is the width under which the parts of the line leave out what each of them is.
const tightLine = 64

// worktreeWords says whether the conversation gets a worktree of its own.
func worktreeWords(s thread.Start, tight bool) string {
	switch {
	case tight && s.Worktree == "yes" && s.Name != "":
		return s.Name
	case tight && s.Worktree == "":
		return "Worktree"
	case s.Worktree == "yes" && s.Name != "":
		return "Worktree: " + s.Name
	case s.Worktree == "yes":
		return "Worktree: a new one"
	case s.Worktree == "no":
		return "Worktree: none"
	}
	return "Worktree: as set"
}

type partProps struct {
	label, title string
	content      func(done func()) element.Node
}

// part is a button that opens what it stands for right above it.
var part = component.New(func(c *state.Ctx, p partProps) element.Node {
	open, setOpen := state.UseState(c, false)
	return ui.Popover(component.PopoverProps{Label: p.title, Side: style.Top, Width: 44, Open: state.Bind(open, setOpen), Content: p.content(func() { setOpen(false) })},
		component.Button(component.ButtonProps{Label: p.label, Material: style.Plain, Tooltip: "Change: " + p.title, Padding: bare, MinWidth: 8, TextWrap: style.WrapTruncate}))
})

func worktreeChoice(begin state.Binding[thread.Start]) func(func()) element.Node {
	return func(done func()) element.Node { return worktreeForm(formProps{begin, done}) }
}

func titleField(begin state.Binding[thread.Start]) func(func()) element.Node {
	return func(done func()) element.Node { return titleForm(formProps{begin, done}) }
}

type formProps struct {
	begin state.Binding[thread.Start]
	done  func()
}

// worktreeForm chooses between a worktree of its own, none, and what the setting says, and names it.
var worktreeForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	var name element.Node
	if p.begin.Get().Worktree == "yes" {
		name = component.Input(component.InputProps{TextField: component.TextField{Placeholder: "Generated", OnSubmit: func(string) { p.done() },
			Field: component.Field[string]{Props: component.Props{Label: "Name of the worktree and its branch"}, Value: p.begin.Field(func(s *thread.Start) *string { return &s.Name })}}})
	}
	return component.Col(component.Props{Gap: 1, Padding: style.XY(1, 0)},
		ui.Quiet("In a worktree of its own, the conversation changes a copy on a branch of its own, and your checkout stays as it is.", ui.Prose),
		component.RadioGroup(component.RadioGroupProps[string]{Field: component.Field[string]{Props: component.Props{Label: "Worktree", AutoFocus: true}, Value: p.begin.Field(func(s *thread.Start) *string { return &s.Worktree })},
			Choices: component.Choices[string]{Options: []component.Choice[string]{{Item: component.Item{Label: "As in the settings"}, Value: ""}, {Item: component.Item{Label: "One of its own"}, Value: "yes"}, {Item: component.Item{Label: "None"}, Value: "no"}}}}),
		name)
})

var titleForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	return component.Col(component.Props{Padding: style.XY(1, 0)}, component.Input(component.InputProps{TextField: component.TextField{Placeholder: "Left empty, the first message names it", OnSubmit: func(string) { p.done() },
		Field: component.Field[string]{Props: component.Props{Label: "Title", AutoFocus: true}, Value: p.begin.Field(func(s *thread.Start) *string { return &s.Title })}}}))
})
