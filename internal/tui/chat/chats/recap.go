package chats

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// recap says what happened in the conversation since the person was last here and in all of it, and what it works with.
var recap = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	host, body := state.UseRef[*element.Host](c, nil), state.UseRef[*element.Host](c, nil)
	since := useSeen(c).Get()[chat.ID]
	visit := func(from time.Time) link.Data[*agentv1.VisitResponse] {
		return link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.VisitResponse, error) {
			if chat.ID == "" {
				return nil, nil
			}
			request := &agentv1.VisitRequest{SessionId: chat.ID, Profile: chat.Profile}
			if !from.IsZero() {
				request.Since = timestamppb.New(from)
			}
			return agentv1connect.NewAgentServiceClient(conn).Visit(ctx, request)
		}, chat.ID, chat.Profile, from.UnixMilli()).On(c, link.TopicSessions)
	}
	lately, whole := visit(since), visit(time.Time{})
	summed := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.RecapResponse, error) {
		if chat.ID == "" {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Recap(ctx, &sessionsv1.RecapRequest{Id: chat.ID, Profile: chat.Profile})
	}, chat.ID, chat.Profile).On(c, link.TopicSessions)
	has := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.InventoryResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Inventory(ctx, &sessionsv1.InventoryRequest{Id: chat.ID, Profile: chat.Profile, Directory: chat.Start.Get().Directory, Platform: icebath.KindTUI})
	}, chat.ID, chat.Profile, chat.Start.Get().Directory).On(c, "skills")
	over := link.Do(c, link.Act[spot]{Name: "Start over", Inline: true, Done: func(_ spot, out link.Outcome) {
		if out.Tone == link.Good {
			chat.Hide()
		}
	}, Call: startOver})

	again := ui.Do("Start over", "o", over, spot{chat.Profile, chat.ID})
	again.Description = "Ends this conversation and starts an empty one in the same folder"
	again.Disabled = again.Disabled || chat.ID == "" || !chat.Mine()
	copied := ui.Do("Copy the conversation", "c", useCopy(c), spot{chat.Profile, chat.ID})
	copied.Disabled = copied.Disabled || chat.ID == ""
	keyed := []ui.Command{again, copied}
	if !useWithin(c, host) {
		keyed[0].Disabled, keyed[1].Disabled = true, true
	}
	ui.UseCommands(c, keyed...)
	ui.UseArrival(c, func() ui.Target { return body.Current })

	var parts []element.Node
	if chat.ID == "" {
		parts = append(parts, ui.Quiet("Nothing was said here yet. What a new conversation works with is below.", ui.Prose))
	} else {
		if !since.IsZero() {
			parts = append(parts, arrived("Since you were here "+words.Ago(time.Since(since)), lately, func(v *agentv1.VisitResponse) element.Node {
				if v.GetMessages() == 0 {
					return ui.Quiet("Nothing new.")
				}
				return visited(v)
			}))
		}
		parts = append(parts, arrived("Last said", summed, func(r *sessionsv1.RecapResponse) element.Node {
			if r.GetUserTurns()+r.GetAssistantTurns() == 0 {
				return ui.Quiet("Nothing yet.")
			}
			return ui.Sheet(told(ui.Fact{Label: "You", Value: r.GetLastAsk()}, ui.Fact{Label: "The agent", Value: r.GetLastReply()})...)
		}), arrived("The whole conversation", whole, visited))
		if r, read := summed.Value(); read {
			parts = append(parts, worked(words, r))
		}
	}
	parts = append(parts, arrived("What it works with", has, func(i *sessionsv1.InventoryResponse) element.Node { return inventory(inventoryProps{i, words}) }))
	if lately.Phase() == link.Loading || whole.Phase() == link.Loading || summed.Phase() == link.Loading || has.Phase() == link.Loading {
		parts = append(parts, component.Spinner(component.SpinnerProps{Label: "Loading"}))
	}
	var waiting element.Node
	if over.Pending() {
		waiting = ui.Quiet("The server asks first, above the message field.", ui.Prose)
	}
	scroll := component.ScrollViewProps{Label: "Recap", Style: ui.Fill}
	scroll.Ref = body
	return component.Col(ui.Filling(component.Props{Ref: host, Gap: 1}),
		ui.Buttons(false, again, copied), waiting, ui.Outcome(over),
		component.ScrollView(scroll, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)))
})

// startOver ends a conversation once the person agreed to the server's own question about it, which the conversation shows like any
// approval. The one that replaces it has the same folder and the profile's settings, and the window follows it there.
func startOver(ctx context.Context, conn link.Conn, at spot) (link.Outcome, error) {
	agent := agentv1connect.NewAgentServiceClient(conn)
	asked, err := agent.Confirm(ctx, &agentv1.ConfirmRequest{SessionId: at.ID, Profile: at.Profile, Command: "new", RequestId: rand.Text(),
		Detail: "This ends the conversation and starts an empty one in the same folder with the profile's settings. What was said here stays in the list of conversations."})
	note := strings.TrimSpace(asked.GetNote())
	if err != nil || !asked.GetOk() {
		return link.Outcome{Tone: link.Note, Said: note}, err
	}
	made, err := agent.Renew(ctx, &agentv1.RenewRequest{SessionId: at.ID, Profile: at.Profile, RequestId: rand.Text()})
	return link.Did(strings.TrimSpace(note + "\n" + strings.Join(made.GetMessages(), "\n"))), err
}

func section(title string, body element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off, Role: "group", Label: title}, ui.Heading(title), body)
}

// arrived is a section that appears once the server answered. One line under all of them says that some are still on their way.
func arrived[T any](title string, d link.Data[T], view func(T) element.Node) element.Node {
	if d.Phase() == link.Loading {
		return nil
	}
	return section(title, ui.Show(d, view))
}

// told leaves out the facts without a value.
func told(all ...ui.Fact) []ui.Fact {
	var kept []ui.Fact
	for _, f := range all {
		if f.Value != "" {
			kept = append(kept, f)
		}
	}
	return kept
}

// visited shows the lines the server sums a visit up in. The title and the ID stand in the header already.
func visited(v *agentv1.VisitResponse) element.Node {
	var all []ui.Fact
	for _, one := range v.GetLines() {
		label, value, _ := strings.Cut(one, ": ")
		if value != v.GetSessionId() && value != v.GetTitle() {
			all = append(all, ui.Fact{Label: label, Value: value})
		}
	}
	return ui.Sheet(all...)
}

// worked lists the tools and the files of the newest turns.
func worked(words *lang.Language, r *sessionsv1.RecapResponse) element.Node {
	var tools, files element.Node
	if len(r.GetTools()) > 0 {
		all := make([]ui.Fact, len(r.GetTools()))
		for i, t := range r.GetTools() {
			all[i] = ui.Fact{Label: t.GetName(), Value: count(words, int(t.GetCalls()), "call", "calls")}
		}
		tools = section("Tools lately", ui.Sheet(all...))
	}
	if len(r.GetFiles()) > 0 {
		files = section("Files lately", component.Text(strings.Join(r.GetFiles(), "\n"), style.Style{TextWrap: style.WrapWord}))
	}
	if tools == nil && files == nil {
		return nil
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, tools, files)
}

type inventoryProps struct {
	*sessionsv1.InventoryResponse
	words *lang.Language
}

// servers are the marks of the states of an MCP server, with the word for each.
var servers = map[string]ui.State{"connected": ui.Good, "connecting": ui.Working, "failed": ui.Failed, "disabled": ui.Off, "idle": ui.Off}

// inventory shows what the conversation works with: the model and the servers, then the tools, the skills and what the server warns about. It
// warns about every tool that cannot run here, which are many, so they open on demand under their number.
var inventory = component.New(func(c *state.Ctx, p inventoryProps) element.Node {
	missing := element.Each(p.GetUnknownToolsets(), func(w string) string { return w }, func(_ int, w string) element.Node {
		return ui.Status(ui.Attention, "Nothing provides the toolset "+w+", which the settings name.")
	})
	size := ""
	if p.GetContextLength() > 0 {
		size = p.words.Number(p.GetContextLength()) + " tokens"
	}
	all := told(ui.Fact{Label: "Model", Value: p.GetModel()}, ui.Fact{Label: "Provider", Value: p.GetProvider()}, ui.Fact{Label: "Context window", Value: size},
		ui.Fact{Label: "Folder", Value: tilde(p.GetDirectory())}, ui.Fact{Label: "Branch", Value: p.GetBranch()}, ui.Fact{Label: "Project", Value: p.GetProject().GetName()})
	for _, s := range p.GetMcpServers() {
		one := ui.Fact{Label: s.GetName(), State: servers[s.GetStatus()], Value: s.GetStatus() + ", " + count(p.words, int(s.GetTools()), "tool", "tools")}
		if s.GetError() != "" {
			one.Notes = []string{s.GetError()}
		}
		all = append(all, one)
	}
	groups := func(title string, all []*sessionsv1.InventoryGroup) component.Panel {
		n, facts := 0, make([]ui.Fact, len(all))
		for i, g := range all {
			n += len(g.GetItems())
			facts[i] = ui.Fact{Label: cmp.Or(g.GetName(), "Others"), Value: strings.Join(g.GetItems(), ", ")}
		}
		return component.Panel{Item: component.Item{ID: title, Label: title, Badge: p.words.Number(n)}, Content: ui.Sheet(facts...)}
	}
	panels := []component.Panel{groups("Tools", p.GetTools()), groups("Skills", p.GetSkills())}
	if n := len(p.GetWarnings()); n > 0 {
		panels = append(panels, component.Panel{Item: component.Item{ID: "Warnings", Label: "Warnings", Badge: p.words.Number(n)}, Content: component.Col(component.Props{FlexShrink: style.Off},
			element.Each(p.GetWarnings(), func(w string) string { return w }, func(_ int, w string) element.Node { return ui.Status(ui.Attention, w) }))})
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, missing, ui.Sheet(all...), component.Accordion(component.AccordionProps{Multiple: true, Panels: panels}))
})
