package storage

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"

	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// promptPart says how large the prompt of a new session is, part by part, and looks after the prompts that sessions keep.
var promptPart = component.View(func(c *state.Ctx) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		if size.W < 110 {
			return scroll("Prompt", sizes(), stored())
		}
		return component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), component.Col(ui.Filling(component.Props{FlexGrow: 3}), scroll("Size of the prompt", sizes())),
			component.Col(ui.Filling(component.Props{FlexGrow: 2}), scroll("Stored prompts", stored())))
	})
})

// sizes measures the prompt a new session starts with, on the surface and in the folder the person chooses.
var sizes = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	surface, setSurface := state.UseState(c, "")
	folder, setFolder := state.UseState(c, "")
	in := state.UseDebounce(c, strings.TrimSpace(folder), typingPause)
	first := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return first.Current })
	surfaces := link.Load(c, func(ctx context.Context, conn link.Conn) (*promptv1.SurfacesResponse, error) {
		return promptv1connect.NewPromptServiceClient(conn).Surfaces(ctx, &promptv1.SurfacesRequest{})
	})
	measured := link.Load(c, func(ctx context.Context, conn link.Conn) (*promptv1.SizeResponse, error) {
		return promptv1connect.NewPromptServiceClient(conn).Size(ctx, &promptv1.SizeRequest{Platform: surface, Directory: in})
	}, surface, in)
	offered, _ := surfaces.Value()
	options := make([]component.Choice[string], 0, len(offered.GetSurfaces()))
	for _, s := range offered.GetSurfaces() {
		choice := component.Choice[string]{Label: s.GetTitle(), Value: s.GetName()}
		if s.GetName() == offered.GetCaller() {
			choice.Description = "This window"
		}
		options = append(options, choice)
	}
	var trouble element.Node
	if surfaces.Err() != nil {
		trouble = ui.Show(surfaces, func(*promptv1.SurfacesResponse) element.Node { return nil })
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Title("The prompt a new session starts with"),
		component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
			ui.Select(component.SelectProps[string]{Label: "Started from", Ref: first, Width: 26, FlexShrink: style.Off, Options: options,
				Value: state.Bind(cmp.Or(surface, offered.GetCaller()), setSurface)}),
			component.Input(component.InputProps{Label: "In the folder", Placeholder: "No folder", Style: ui.Fill, Value: state.Bind(folder, setFolder)})),
		trouble, ui.Show(measured, func(s *promptv1.SizeResponse) element.Node { return promptSheet(words, s) }))
})

func promptSheet(words *lang.Language, s *promptv1.SizeResponse) element.Node {
	size := func(n int64) string { return words.Size(float64(n)) }
	sections := make([]part, len(s.GetSections()))
	for i, p := range s.GetSections() {
		sections[i] = part{name: archive.Clean(p.GetName()), about: p.GetTier(), size: float64(p.GetBytes()), shown: size(p.GetBytes())}
	}
	tiers := make([]part, len(s.GetTiers()))
	for i, p := range s.GetTiers() {
		tiers[i] = part{name: archive.Clean(p.GetName()), size: float64(p.GetBytes()), shown: size(p.GetBytes())}
	}
	toolsets := make([]part, len(s.GetToolsets()))
	for i, t := range s.GetToolsets() {
		toolsets[i] = part{name: archive.Clean(t.GetName()), about: counted(words, t.GetTools(), "one tool", "%d tools"), size: float64(t.GetBytes()), shown: size(t.GetBytes())}
	}
	files := make([]ui.Fact, len(s.GetContextFiles()))
	for i, f := range s.GetContextFiles() {
		at := ui.Off
		switch f.GetStatus() {
		case "loaded":
			at = ui.Good
		case "truncated", "flagged", "blocked", "unreadable":
			at = ui.Attention
		}
		files[i] = ui.Fact{Label: f.GetLabel(), Value: f.GetStatus() + ", about " + counted(words, f.GetTokens(), "one token", "%d tokens"), State: at, Notes: []string{archive.Clean(f.GetPath())}}
	}
	var looked element.Node
	if len(files) > 0 {
		looked = group("Files it looked for", ui.Sheet(files...))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero},
		ui.Sheet(ui.Fact{Label: "Instructions", Value: size(s.GetBytes()) + ", " + counted(words, s.GetChars(), "one character", "%d characters")},
			ui.Fact{Label: "Descriptions of tools", Value: size(s.GetToolBytes()) + ", " + counted(words, s.GetTools(), "one tool", "%d tools")},
			ui.Fact{Label: "Model", Value: cmp.Or(s.GetModel(), "None chosen")}),
		group("Instructions, in the order they are sent", shares(sections...)), group("Instructions by how long a provider can cache them", shares(tiers...)),
		group("Tools", shares(toolsets...)), looked)
}

// stored looks after the prompts that sessions keep, which are built once and sent again with each message.
var stored = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	found, keep := state.UseState[*sessionsv1.RepairPromptsResponse](c, nil)
	refresh := link.Do(c, link.Act[string]{Name: "Refresh the stored prompts", Inline: true,
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Refresh the stored prompts?", Yes: "Refresh", Text: "Every session of this profile builds its prompt again with its next message, with the skills, tools and memory of that moment. That message costs more, because the provider has no cached copy of the new prompt."}
		},
		Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
			done, err := sessionsv1connect.NewSessionServiceClient(conn).RefreshPrompts(ctx, &sessionsv1.RefreshPromptsRequest{RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			if done.GetSessions() == 0 {
				return link.Outcome{Tone: link.Note, Said: "No session keeps a prompt so far, so there was nothing to refresh."}, nil
			}
			return link.Did(counted(words, done.GetSessions(), "One session builds its prompt again with its next message.", "%d sessions build their prompts again with their next message.")), nil
		}})
	mend := link.Do(c, link.Act[int]{Name: "Check the stored prompts", Inline: true,
		Ask: func(broken int) *link.Question {
			if broken == 0 {
				return nil
			}
			return &link.Question{Title: "Repair " + counted(words, broken, "one stored prompt", "%d stored prompts") + "?", Yes: "Repair", Text: "Each is cleared, and its session builds a new one with its next message. That message costs more, because the provider has no cached copy of the new prompt."}
		},
		Call: func(ctx context.Context, conn link.Conn, broken int) (link.Outcome, error) {
			got, err := sessionsv1connect.NewSessionServiceClient(conn).RepairPrompts(ctx, &sessionsv1.RepairPromptsRequest{Apply: broken > 0, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			keep(got)
			return checkedPrompts(words, got, broken > 0), nil
		}})

	// A repair answers with what the check before it found, so what is left afterwards is what was held.
	broken := found.GetFindings()
	if len(found.GetCleared())+len(found.GetHeld()) > 0 {
		broken = nil
	}
	commands := []ui.Command{ui.Do("Check for broken ones", "", mend, 0), ui.Do("Refresh all", "", refresh, "")}
	if n := len(broken) + len(found.GetHeld()); n > 0 {
		commands = append([]ui.Command{ui.Do("Repair "+counted(words, n, "one", "%d"), "", mend, n)}, commands...)
	}
	list := func(title string, at ui.State, all []*sessionsv1.PromptFinding) element.Node {
		if len(all) == 0 {
			return nil
		}
		rows := make([]element.Node, len(all))
		for i, f := range all {
			rows[i] = component.Row(component.Props{Key: f.GetId(), Gap: 1, MinWidth: style.Zero}, ui.Mark(at),
				component.Col(component.Props{Style: ui.Fill}, component.Text(f.GetId(), ui.Line), ui.Quiet(brief(f.GetReason()), ui.Prose)))
		}
		return group(title, rows...)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Title("Stored prompts"),
		ui.Quiet("A session keeps the prompt it started with, so the provider can cache it. Refresh them when sessions should learn of new skills, tools or memory. One that was built while tools were missing is broken, and its session does not know how to use them.", ui.Prose),
		ui.Buttons(false, commands...), reveal(revealed{standing(refresh) + standing(mend), element.Fragment(ui.Outcome(refresh), ui.Outcome(mend))}), list("Broken", ui.Failed, broken),
		list("Left alone, because they are in use", ui.Attention, found.GetHeld()), list("Could not be checked", ui.Plain, found.GetUnverifiable()))
})

// brief returns the start of a reason, since one about missing guidance quotes all of that guidance.
func brief(reason string) string {
	const most = 160
	text := []rune(archive.Clean(reason))
	if len(text) <= most {
		return string(text)
	}
	return strings.TrimSpace(string(text[:most])) + "..."
}

// checkedPrompts says what a check of the stored prompts found, or what a repair did.
func checkedPrompts(words *lang.Language, got *sessionsv1.RepairPromptsResponse, applied bool) link.Outcome {
	var out link.Outcome
	broken := len(got.GetFindings())
	switch {
	case applied:
		out.Said = counted(words, len(got.GetCleared()), "One prompt was repaired.", "%d prompts were repaired.")
		if held := len(got.GetHeld()); held > 0 {
			out.Tone, out.Detail = link.Warned, counted(words, held, "One session is in use and keeps its prompt.", "%d sessions are in use and keep their prompts.")
		}
	case broken == 0:
		out.Said = "No stored prompt is broken."
	default:
		out.Tone, out.Said = link.Warned, counted(words, broken, "One stored prompt is broken.", "%d stored prompts are broken.")
	}
	if n := len(got.GetUnverifiable()); n > 0 {
		out.Detail = strings.TrimSpace(out.Detail + "\n" + counted(words, n, "One could not be checked.", "%d could not be checked."))
	}
	return out
}
