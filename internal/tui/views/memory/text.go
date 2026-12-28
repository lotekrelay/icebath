package memory

import (
	"context"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// textProps are the props of textEditor.
type textProps struct {
	label string                                       // Label for the text
	about string                                       // Explanation above the editor
	text  string                                       // Initial text
	save  func(ctx context.Context, text string) error // Saves the new text. The editor closes after a successful save.
}

// textEditor is a page for editing a full text, such as a note or a skill's document.
var textEditor = component.New(func(c *state.Ctx, props textProps) element.Node {
	env := kit.Use(c)
	text, setText := state.UseState(c, props.text)
	sent := useSending(c)
	shows := useShows(c)
	save := kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: sent.busy || text == props.text, Do: func() {
		sent.run(func(ctx context.Context) error {
			if err := props.save(ctx, text); err != nil {
				return err
			}
			if shows.Load() {
				env.Back()
			}
			return nil
		})
	}}
	cancel := kit.Action{Label: kit.T("Cancel"), Do: func() { env.Back() }}
	if text != props.text {
		cancel.Confirm = kit.T("Leave the editor? Your changes are not saved.")
	}
	return kit.Body(kit.BodyProps{About: props.about, Group: kit.T("Editor"), Actions: []kit.Action{save, cancel}},
		sent.status(),
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Key: "text", Label: props.label, AutoFocus: true, Style: kit.Fill},
				Value: state.Bind(text, setText),
			}},
			ExternalEditor: true,
			OnEditorError:  func(err error) { env.Fail(kit.T("Open your editor"), err) },
		}),
	)
})

// editText opens a page for editing a full text.
func editText(env *kit.Env, title string, props textProps) {
	env.Push(title, textEditor(props))
}

// document shows Markdown. If the text starts with settings, like a skill's document, they show in a separate block at the top.
func document(text string) element.Node {
	head, body := frontmatter(text)
	var top element.Node
	if head != "" {
		top = component.CodeBlock(component.CodeBlockProps{
			Props: component.Props{Style: style.Style{FlexShrink: style.Off}}, Code: head, Language: "yaml",
		})
	}
	return component.Col(component.Props{Gap: 1}, top, component.Markdown(component.MarkdownProps{Content: body}))
}

// frontmatter splits a skill's document into the settings between the two dashed lines at the top and the text below them.
func frontmatter(text string) (head, body string) {
	rest, ok := strings.CutPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "---\n")
	if !ok {
		return "", text
	}
	head, body, ok = strings.Cut(rest, "\n---\n")
	if !ok {
		return "", text
	}
	return strings.TrimSpace(head), strings.TrimLeft(body, "\n")
}
