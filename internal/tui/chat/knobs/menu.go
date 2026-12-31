package knobs

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type menuProps struct {
	facts facts
	close func()
	open  func(knob)
}

// panels are the panels the menu lists, with the key that opens each and what it shows. A result is opened from the transcript.
var panels = []struct {
	panel      thread.Panel
	key, about string
}{
	{thread.Chats, "alt+l", "Every conversation, with search"}, {thread.History, "alt+h", "Go back to a message, restore files"},
	{thread.Queue, "alt+q", "Messages that wait for the reply"}, {thread.Agents, "alt+u", "Subagents, running and finished"},
	{thread.Goal, "", "What the agent works toward"}, {thread.Context, "", "What fills the context window"},
	{thread.Usage, "", "Tokens and cost"}, {thread.Folder, "", "The working folder and its worktrees"}, {thread.Processes, "", "What runs in the background"},
	{thread.Lines, "", "Shell lines you ran here"}, {thread.Recap, "", "What happened in this conversation"}, {thread.Voice, "", "Talking instead of typing"},
	{thread.Settings, "", "All that holds here, shortcuts and checks"}, {thread.Defaults, "", "How conversations behave unless one says otherwise"},
}

// menu lists every control and panel of this conversation with its key, and finds its commands by name.
var menu = component.New(func(c *state.Ctx, p menuProps) element.Node {
	f, chat := p.facts, p.facts.chat
	query, ask := state.UseState(c, "")
	early, hurry := state.UseState(c, "") // The words Enter was pressed for before what they name was here.
	asks, again := state.UseState(c, "")  // The words such an Enter did nothing for, since what it would do changes something.
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*slashv1.Command, error) {
		got, err := slashv1connect.NewSlashServiceClient(conn).List(ctx, &slashv1.ListRequest{Profile: f.profile, Surface: icebath.KindTUI, Folder: chat.State().GetDirectory()})
		return got.GetCommands(), err
	}, f.profile)

	var all []component.Command
	taken := map[string]bool{"alt+o": true}
	opens := map[string]bool{} // The rows that change nothing by themselves.
	control := func(k knob, key string, words ...string) {
		opens["knob:"+string(k)] = true
		title, about := f.title(k)
		if key != "" {
			taken[key] = true
		}
		all = append(all, component.Command{Item: component.Item{ID: "knob:" + string(k), Label: title, Description: f.words(k, f.now(k)) + ", " + f.source(k), Group: "What holds here",
			Keywords: append(words, about, string(k))}, Keys: one(key), Run: func() { p.open(k) }})
	}
	_, settled := f.settings.Value()
	if settled && f.knobs != nil {
		control(model, "alt+m", "llm", "provider")
		control(effort, "alt+e", "reasoning", "thinking")
		control(speed, "alt+s", "fast")
		if f.knobs.GetAccounts() > 1 {
			control(account, "")
			control(limit, "", "exhausted", "quota")
		}
		control(mixture, "", "advisers", "moa")
	}
	if f.rule != nil && !f.rule.GetLaunched() {
		control(approvals, "", "approvals", "yolo", "permission")
	}
	if f.setting(edits) != nil {
		control(edits, "", "approvals", "files", "permission")
		control(busy, "", "queue", "steer", "interrupt")
		control(personality, "", "tone")
	}
	broken := false
	fails := func(id, what string, err error, has bool, reload func()) {
		if err != nil && !has {
			broken = true
			all = append(all, component.Command{Item: component.Item{ID: "broken:" + id, Label: what + " not read", Description: link.Sentence(err), Group: "What holds here",
				Keywords: strings.Fields(query)}, Run: reload})
		}
	}
	fails("settings", "Settings", f.settings.Err(), settled, f.settings.Reload)
	fails("chat", "Model", chat.Knobs.Err(), f.knobs != nil, chat.Knobs.Reload)
	fails("rules", "Approvals", f.rules.Err(), f.rule != nil, f.rules.Reload)
	for _, at := range panels {
		opens["panel:"+string(at.panel)] = true
		if at.key != "" {
			taken[at.key] = true
		}
		all = append(all, component.Command{Item: component.Item{ID: "panel:" + string(at.panel), Label: at.panel.Title(), Description: at.about, Group: "Panels", Keywords: []string{string(at.panel)}},
			Keys: one(at.key), Run: func() { chat.Show(at.panel, "") }})
	}
	// The parts of the conversation register the rest of what can be done here with their keys.
	for _, k := range ui.Commands(c) {
		if k.Run == nil || len(k.Keys) == 0 || !k.Global || k.Group == "Everywhere" && k.Label != "New chat" && k.Label != "Voice" || taken[k.Keys[0]] {
			continue
		}
		taken[k.Keys[0]] = true
		k.ID, k.Group = "do:"+k.Keys[0], "Do"
		all = append(all, k)
	}
	if words := strings.TrimSpace(query); words != "" {
		commands, _ := listed.Value()
		for _, k := range commands {
			if !k.GetNeedsSession() || chat.ID == "" || k.GetSkill() {
				continue
			}
			name := "/" + k.GetName()
			opens[name] = k.GetReadOnly() || k.GetUiAction() != nil || k.GetArgumentRequired()
			all = append(all, component.Command{Item: component.Item{ID: name, Label: name, Description: k.GetHelp(), Group: "Commands", Keywords: k.GetAliases()}, Run: func() {
				if k.GetArgumentRequired() {
					chat.Write(thread.Draft{Text: name + " "})
				} else {
					chat.Say(name)
				}
			}})
		}
		if listed.Err() != nil {
			all = append(all, component.Command{Item: component.Item{ID: "broken", Label: "Commands not listed", Description: link.Sentence(listed.Err()), Group: "Commands",
				Keywords: strings.Fields(words)}, Run: listed.Reload})
		}
	}
	fits := matching(all, query)
	var top *component.Command
	if len(fits) > 0 {
		first := fits[0]
		top = &first
	}
	// The palette drops an Enter it has no row for. One pressed while rows are on their way waits until all of them are here and then takes the
	// first that fits, as long as the person does nothing else. What it does is not on screen yet, so by itself it only opens and shows.
	controls := !settled && f.settings.Err() == nil || f.knobs == nil && chat.Knobs.Err() == nil || f.rule == nil && f.rules.Err() == nil
	commands := listed.Phase() == link.Loading
	failed := broken || listed.Err() != nil
	coming := !failed && (controls || commands && (early != "" || len(fits) == 0))
	take := state.UseEffectEvent(c, func() {
		if early == "" || coming {
			return
		}
		hurry("")
		switch {
		case early != query || top == nil || failed:
		case opens[top.ID]:
			p.close()
			top.Run()
		default:
			again(query)
		}
	})
	state.UseEffect(c, func() state.Cleanup { take(); return nil }, state.On(early, coming))
	switch say := func(words string) {
		fits = append(fits, component.Command{Item: component.Item{ID: "say", Label: words, Group: "Enter"}})
	}; {
	case early != "":
		say("Waits for the rest of the list, then opens the first match")
	case asks != "" && asks == query && top != nil:
		say("The list is here. Press Enter again for " + top.Label)
	}
	pressed := func(ev *event.KeyEvent) {
		if !ev.Matches("enter") {
			hurry("")
			again("")
		} else if coming && strings.TrimSpace(query) != "" {
			ev.PreventDefault()
			ev.StopPropagation()
			if !ev.Repeat {
				hurry(query)
			}
		}
	}
	return ui.Palette(component.CommandPaletteProps{Label: "This conversation", Open: state.Bind(true, func(bool) { p.close() }), Commands: fits, Grouped: true,
		MaxRows: 26, Width: style.Clamp(40, style.Full-6, 88), Capture: event.Handlers{OnKeyDown: pressed, OnMouseDown: func(*event.MouseEvent) { hurry("") }},
		Filter: component.Filter{Query: state.Bind(query, ask), Manual: true, Loading: query != "" && (controls || commands), Placeholder: "Controls, panels and commands of this conversation"}})
})

// matching returns the commands that hold every word of the query, in the order of how well their names fit, and all without a query.
func matching(all []component.Command, query string) []component.Command {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return all
	}
	rank := map[string]int{}
	typed := strings.HasPrefix(words[0], "/")
	fits := slices.DeleteFunc(all, func(k component.Command) bool {
		label, other := strings.ToLower(k.Label), strings.ToLower(k.Description+" "+strings.Join(k.Keywords, " "))
		if strings.HasPrefix(k.ID, "/") && !typed {
			rank[k.ID] += 100 // The controls and panels come before the commands that do the same.
		}
		for _, word := range words {
			switch {
			case strings.HasPrefix(strings.TrimPrefix(label, "/"), strings.TrimPrefix(word, "/")):
			case strings.Contains(label, word):
				rank[k.ID]++
			case strings.Contains(other, word):
				rank[k.ID] += 10
			default:
				return true
			}
		}
		return false
	})
	slices.SortStableFunc(fits, func(a, b component.Command) int { return rank[a.ID] - rank[b.ID] })
	return fits
}

// one returns the keys of a command with at most one.
func one(key string) []string {
	if key == "" {
		return nil
	}
	return []string{key}
}
