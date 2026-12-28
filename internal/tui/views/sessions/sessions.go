// Package sessions has the views for a profile's sessions: the browser for all sessions and the running sessions, the search across
// their messages, and the history view for the chat's session.
package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: "resume", Title: kit.T("Sessions"), Group: kit.T("Sessions"),
			About:    kit.T("Continue an earlier session, or manage the running sessions"),
			Keywords: []string{"switch", "continue", "branch", "delete", "rename", "pin", "archive", "running", "open"},
			Render: func(arg string) element.Node {
				return resume(newBrowsing(arg))
			},
		},
		{
			ID: "search", Title: kit.T("Search sessions"), Group: kit.T("Sessions"),
			About:    kit.T("Find words in every session's messages"),
			Keywords: []string{"find", "messages", "full text"},
			Render: func(arg string) element.Node {
				return search(newSearching(arg))
			},
		},
		{
			ID: "history", Title: kit.T("History"), Group: kit.T("Sessions"),
			About:    kit.T("Reread your messages in this session, take them back, or branch from them"),
			Keywords: []string{"rewind", "undo", "prompts", "transcript", "timeline"},
			Render: func(arg string) element.Node {
				// A number selects the message with that number in /history. Anything else is ignored.
				number, _ := strconv.Atoi(strings.TrimSpace(arg))
				return history(historyProps{places: &chatPlaces{number: number, of: map[string]*place{}}})
			},
		},
	}
}

// stored returns the client for stored sessions.
func stored(env *kit.Env) sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(env.Conn())
}

// agent returns the client for running sessions.
func agent(env *kit.Env) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(env.Conn())
}

// serverFolder returns this program's folder if the server runs on the same computer, and an empty string otherwise.
func serverFolder(env *kit.Env) string {
	if icebath.SameComputer(env.Client.Reach().Server) {
		return env.Folder
	}
	return ""
}

// zone returns this computer's time zone name, such as Europe/Berlin, or an empty string if it is unknown.
func zone() string {
	if name := os.Getenv("TZ"); name != "" {
		return strings.TrimPrefix(name, ":")
	}
	path, err := filepath.EvalSymlinks("/etc/localtime")
	if err != nil {
		return ""
	}
	_, name, _ := strings.Cut(filepath.ToSlash(path), "/zoneinfo/")
	return name
}

// titleOf returns a session's title, or the beginning of its first message if it is untitled.
func titleOf(s *sessionsv1.Session) string {
	return kit.Or(line(s.GetTitle()), line(s.GetPreview()), kit.T("Untitled session"))
}

// line returns text as a single line.
func line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sum joins the parts that are not empty into one line, separated by dots.
func sum(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// when formats a server timestamp as a date and time in this computer's time zone.
func when(at *timestamppb.Timestamp) string {
	return kit.When(at.AsTime().Local())
}

// ago formats a server timestamp as the time that has passed since then.
func ago(at *timestamppb.Timestamp) string {
	return kit.Ago(at.AsTime().Local())
}

// openSession returns a function that shows a session in the chat.
func openSession(env *kit.Env, id, profile string) func() {
	return func() { env.OpenSession(id, profile) }
}

// useReload calls reload whenever one of deps changes after the component has mounted.
func useReload(c *state.Ctx, reload func(), deps ...any) {
	mounted := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if mounted.Current {
			reload()
		}
		mounted.Current = true
		return nil
	}, state.On(deps...))
}

// useChanges returns the latest signal that the profile's stored sessions have changed. Each signal is a new pointer. The first signal
// on every stream asks for the whole list, which covers any changes from before the stream was connected.
func useChanges(c *state.Ctx) kit.Query[*sessionsv1.WatchResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*sessionsv1.WatchResponse)) *icebath.Follower {
		return env.Client.FollowSessions(ctx, each, icebath.FollowOptions{})
	})
}

// useSelected keeps a list's selection on an existing row. If the selected row disappears, the row that moved into its position is
// selected.
func useSelected(c *state.Ctx, store *state.Store[string], keys []string) state.Binding[string] {
	last := state.UseRef(c, 0)
	selected := state.Use(c, store.Binding())
	state.UseEffect(c, func() state.Cleanup {
		if len(keys) == 0 {
			return nil
		}
		if at := slices.Index(keys, store.Get()); at >= 0 {
			last.Current = at
		} else {
			store.Set(keys[min(last.Current, len(keys)-1)])
		}
		return nil
	}, state.On(keys, selected.Get()))
	return selected
}

// landing records whether the focus has moved to a tabbed page's content since the page appeared.
type landing struct {
	done bool
}

// landings provides the landing for the page around a component, or nil on a page without tabs.
var landings = state.NewContext[*landing](nil)

// focused moves the focus to the first focusable element in its children, once when it appears. If the user has switched tabs with the
// keyboard or is typing in a field, the focus stays there.
var focused = component.View(func(c *state.Ctx) element.Node {
	inside := state.UseRef(c, element.FragmentHandle{})
	env, page := kit.Use(c), state.Use(c, landings)
	state.UseEffect(c, func() state.Cleanup {
		role := ""
		if p := env.Program(); p != nil {
			role = p.Read(app.ActiveElement).Role()
		}
		if role == "textbox" || role == "tab" && page != nil && page.done {
			return nil
		}
		if page != nil {
			page.done = true
		}
		inside.Current.Focus()
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, element.Children(c)...)
})

// tabsProps are the props for tabs.
type tabsProps struct {
	at  *state.Store[string] // The visible tab's ID
	all []kit.Tab
}

// tabs is like kit.Tabs but keeps the visible tab in a store, so that the same tab shows when the user comes back from a page above.
var tabs = component.New(func(c *state.Ctx, props tabsProps) element.Node {
	page := state.UseMemo(c, func() *landing { return &landing{} }, state.OnMount)
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return element.Provide(landings, page, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Use(c, props.at.Binding()),
	}))
})

// sourceOf returns a readable label for the server's name for a session or message source.
func sourceOf(name string) string {
	switch name {
	case "tui":
		return kit.T("Terminal")
	case "cli", "oneshot":
		return kit.T("Command line")
	case "webapp":
		return kit.T("Web")
	case "acp":
		return kit.T("Editor")
	case "local":
		return kit.T("An icebath client")
	case "cron":
		return kit.T("Scheduled job")
	case "kanban":
		return kit.T("Task board")
	}
	return kit.Humanize(name)
}

// told shows the messages from a session's end hooks, or a toast with the title if there are no messages.
func told(env *kit.Env, title string, messages []string) {
	if len(messages) == 0 {
		env.Done(title)
		return
	}
	env.Show(title, component.Markdown(component.MarkdownProps{Content: strings.Join(messages, "\n\n")}))
}

// column is a box that fills the available space and stacks its children with an empty line between them.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}
