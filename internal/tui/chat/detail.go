package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type detailProps struct {
	ctrl *Controller
	line line
}

// messageDetail is the page for a single message: its full text and reasoning, every tool call with its arguments and full result,
// and the files that the results saved.
var messageDetail = component.New(func(c *state.Ctx, props detailProps) element.Node {
	theme := state.Use(c, app.Theme)
	env := kit.Use(c)
	m := props.line.entry.Message
	session, profile := props.ctrl.Session()
	// The transcript shortens a long message. The server has the full text.
	whole := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.Message, error) {
		if !m.GetTruncated() && !m.GetResult().GetCut() {
			return m, nil
		}
		answer, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Expand(ctx, &sessionsv1.ExpandRequest{
			Id: session, Profile: profile, Message: m.GetId(),
		})
		if err != nil {
			return m, nil
		}
		return answer.GetMessage(), nil
	}, session, m.GetId())
	if whole.Loaded {
		m = whole.Value
	}
	copyText := kit.Action{Label: kit.T("Copy the text"), Key: "y", Do: func() { env.Copy(m.GetText()) }}
	rows := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("From"), Value: kit.Enum(m.GetRole())},
		kit.Fact{Label: kit.T("When"), Value: kit.When(m.GetTime().AsTime())},
		kit.Fact{Label: kit.T("Tokens"), Value: nonZero(m.GetTokens())},
		kit.Fact{Label: kit.T("Finish reason"), Value: m.GetFinishReason()},
	)}
	if thought := kit.Or(m.GetShownReasoning(), m.GetReasoning()); thought != "" {
		rows = append(rows, kit.Section(kit.T("Reasoning"),
			component.Text(thought, style.Style{Ink: style.Ink{FG: theme.FGSecondary, Attrs: style.Italic}})))
	}
	if said := kit.Or(m.GetShown(), m.GetText()); strings.TrimSpace(said) != "" && m.GetRole() != sessionsv1.Role_ROLE_TOOL {
		rows = append(rows, kit.Section(kit.T("Text"), component.Markdown(component.MarkdownProps{Content: said})))
	}
	if m.GetRole() == sessionsv1.Role_ROLE_TOOL {
		rows = append(rows, kit.Section(kit.T("Result"), resultBody(theme, m, true)), saved(env, session, profile, m))
	}
	for i, call := range m.GetToolCalls() {
		label := call.GetName()
		if labels := call.GetLabels(); len(labels) > 0 {
			label = kit.Or(labels[0].GetText(), label)
		}
		parts := []element.Node{component.CodeBlock(component.CodeBlockProps{
			Code: pretty(call.GetArguments()), Language: "json", Header: element.Fragment(),
		})}
		if i < len(props.line.results) && props.line.results[i] != nil {
			result := props.line.results[i]
			parts = append(parts, resultDetail(resultProps{ctrl: props.ctrl, message: result}).Key(call.GetId()))
		} else {
			parts = append(parts, kit.Quiet(kit.T("It has no result yet.")))
		}
		rows = append(rows, kit.Section(label, parts...))
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{copyText}, Scroll: true}, rows...)
})

type resultProps struct {
	ctrl    *Controller
	message *sessionsv1.Message
}

// resultDetail shows a tool's full result.
var resultDetail = component.New(func(c *state.Ctx, props resultProps) element.Node {
	theme := state.Use(c, app.Theme)
	env := kit.Use(c)
	m := props.message
	session, profile := props.ctrl.Session()
	whole := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.Message, error) {
		if !m.GetTruncated() && !m.GetResult().GetCut() {
			return m, nil
		}
		answer, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Expand(ctx, &sessionsv1.ExpandRequest{
			Id: session, Profile: profile, Message: m.GetId(),
		})
		if err != nil {
			return m, nil
		}
		return answer.GetMessage(), nil
	}, session, m.GetId())
	if whole.Loaded {
		m = whole.Value
	}
	var notes element.Node
	if said := m.GetResult().GetNotes(); said != "" {
		notes = kit.Quiet(said)
	}
	return component.Col(component.Props{}, resultBody(theme, m, true), notes, saved(env, session, profile, m))
})

// saved lists the files that a result saved on the server, with a button for reading each file.
func saved(env *kit.Env, session, profile string, m *sessionsv1.Message) element.Node {
	files := m.GetResult().GetSaved()
	if len(files) == 0 {
		return nil
	}
	rows := make([]element.Node, 0, len(files)+1)
	rows = append(rows, kit.Quiet(kit.T("Saved on the server:")))
	for _, f := range files {
		rows = append(rows, component.Row(component.Props{Gap: 1, AlignItems: style.Center},
			component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Read"), Style: style.Style{Height: 1},
				Listeners: kit.OnClick(func() { readSaved(env, session, profile, m.GetId(), f) }),
			}}),
			component.Text(f.GetPath(), style.Style{TextWrap: style.WrapTruncate}),
			kit.Quiet(kit.Enum(f.GetKind())),
		))
	}
	return component.Col(component.Props{}, rows...)
}

// readSaved reads a file that a result saved and shows it.
func readSaved(env *kit.Env, session, profile string, message int64, f *toolsv1.SavedFile) {
	env.Go(kit.T("Read the saved output"), func(ctx context.Context) error {
		stream, err := toolsv1connect.NewToolServiceClient(env.Conn()).Saved(ctx, &toolsv1.SavedRequest{
			Profile: profile, SessionId: session, Message: message, Path: f.GetPath(),
		})
		if err != nil {
			return err
		}
		var content bytes.Buffer
		kind, gone := "", ""
		err = kit.Each(stream, func(part *toolsv1.SavedResponse) {
			content.Write(part.GetData())
			kind, gone = kit.Or(kind, part.GetMimeType()), kit.Or(gone, part.GetExpired())
		})
		if err != nil {
			return err
		}
		switch {
		case gone != "":
			env.Show(f.GetPath(), kit.Quiet(gone))
		case strings.HasPrefix(kind, "image/"):
			env.Show(f.GetPath(), kit.Picture(content.Bytes(), f.GetPath(), style.Style{Height: 24}))
		case utf8.Valid(content.Bytes()):
			env.Show(f.GetPath(), component.Text(content.String()))
		default:
			env.Show(f.GetPath(), kit.Quiet(kit.T("This file (%s, %s) cannot be shown as text.", kit.Size(float64(content.Len())), kind)))
		}
		return nil
	})
}

// pretty indents JSON over several lines. It returns any other text unchanged.
func pretty(raw string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(raw), "", "  ") != nil {
		return raw
	}
	return out.String()
}

// nonZero formats a number, or returns an empty string for zero.
func nonZero(n int64) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}
