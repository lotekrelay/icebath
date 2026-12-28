// Package projects has the views for the agent's work: projects with their folders and sessions, git worktrees for sessions, commands
// that run in the background, and workspace files.
package projects

import (
	"context"
	"path"
	"strings"
	"time"
	"unicode"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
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
			ID: "projects", Title: kit.T("Projects"), Group: kit.T("Tools"),
			About:    kit.T("Folders grouped into projects, with their sessions"),
			Keywords: []string{"project", "folder", "repository", "workspace", "board", "sessions", "cd"},
			Render:   func(arg string) element.Node { return projectsView(arg) },
		},
		{
			ID: "worktree", Title: kit.T("Worktrees"), Group: kit.T("Tools"), Aliases: []string{"worktrees"},
			About:    kit.T("Separate repository checkouts for sessions"),
			Keywords: []string{"git", "branch", "prune", "archive", "checkout"},
			Render: func(arg string) element.Node {
				if arg == "worktrees" {
					arg = "" // This is the alias itself, not an argument.
				}
				return worktreesView(arg)
			},
		},
		{
			ID: "processes", Title: kit.T("Processes"), Group: kit.T("Tools"),
			About:    kit.T("Commands that the agent left running in the background"),
			Keywords: []string{"ps", "background", "terminal", "kill", "stop", "output"},
			Render:   func(arg string) element.Node { return processesView(arg) },
		},
		{
			ID: "files", Title: kit.T("Files"), Group: kit.T("Tools"),
			About:    kit.T("Read, edit and compare the agent's files"),
			Keywords: []string{"folder", "edit", "git", "diff", "changes", "open", "workspace"},
			Render:   func(arg string) element.Node { return filesView(arg) },
		},
	}
}

// split splits a slash command's argument into words. Quotes keep text with spaces together.
func split(line string) []string {
	var words []string
	var word strings.Builder
	var quote rune
	open := false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, open = r, true
		case unicode.IsSpace(r):
			if open {
				words, open = append(words, word.String()), false
				word.Reset()
			}
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words
}

// options separates the flags from a command's other words. The flag "--stat" becomes the option "stat". A flag that is listed in
// values takes its value from the next word or from the text after "=".
func options(words []string, values ...string) (rest []string, given map[string]string) {
	given = map[string]string{}
	for i := 0; i < len(words); i++ {
		name, ok := strings.CutPrefix(words[i], "--")
		if !ok || name == "" {
			rest = append(rest, words[i])
			continue
		}
		name, value, _ := strings.Cut(name, "=")
		for _, v := range values {
			if v == name && value == "" && i+1 < len(words) {
				i++
				value = words[i]
			}
		}
		given[name] = value
	}
	return rest, given
}

// has reports whether an option was given.
func has(given map[string]string, name string) bool {
	_, ok := given[name]
	return ok
}

// here reports whether the server runs on this computer, which means that both use the same folders.
func here(env *kit.Env) bool {
	return icebath.SameComputer(env.Client.Reach().Server)
}

// workFolder returns the first folder to show in a view about folders: the session's working folder, or the program's starting folder
// if the server runs on this computer. Otherwise it returns an empty string.
func workFolder(env *kit.Env, session kit.Session) string {
	if session.Folder != "" {
		return session.Folder
	}
	if here(env) {
		return env.Folder
	}
	return ""
}

// useSignal returns the server's latest change signal for the topics. Each signal is a new pointer.
func useSignal(c *state.Ctx, topics ...string) *agentv1.Change {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*agentv1.Change)) *icebath.Follower {
		return env.Client.FollowChanges(ctx, &agentv1.ChangesRequest{Profile: env.Profile(), Topics: topics}, each, icebath.FollowOptions{})
	}).Value
}

// useSessionSignal returns the latest signal that sessions have changed. It returns at most one signal every two seconds, because a
// session changes constantly while it replies.
func useSessionSignal(c *state.Ctx) *sessionsv1.WatchResponse {
	env := kit.Use(c)
	latest := kit.UseFollow(c, func(ctx context.Context, each func(*sessionsv1.WatchResponse)) *icebath.Follower {
		return env.Client.FollowSessions(ctx, each, icebath.FollowOptions{})
	}).Value
	return state.UseThrottle(c, latest, 2*time.Second)
}

// useStart runs fn once, after the component mounts. It does not run fn again when a covered page becomes visible.
func useStart(c *state.Ctx, fn func()) {
	started := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if !started.Current {
			started.Current = true
			fn()
		}
		return nil
	}, state.OnMount)
}

// dimmed shows text in the secondary color. The text fills the remaining width in a row and is truncated to fit.
var dimmed = component.New(func(c *state.Ctx, said string) element.Node {
	theme := state.Use(c, app.Theme)
	return component.Text(said, style.Style{
		Ink: style.Ink{FG: theme.FGSecondary}, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero,
	})
})

// short shows text on one line and truncates it to fit.
func short(said string) element.Node {
	return component.Text(line(said), style.Style{TextWrap: style.WrapTruncate, FlexShrink: style.On, MinWidth: 6})
}

// scrolled stacks children vertically and scrolls when they do not fit.
func scrolled(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// line returns text as a single line.
func line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// joined joins the nonempty parts with a dot between them.
func joined(parts ...string) string {
	var said []string
	for _, p := range parts {
		if p != "" {
			said = append(said, p)
		}
	}
	return strings.Join(said, " · ")
}

// at converts a protocol timestamp to a time. Nil becomes the zero time.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// titleOf returns a session's title, or its preview if the title is empty.
func titleOf(s *sessionsv1.Session) string {
	return kit.Or(line(s.GetTitle()), line(s.GetPreview()), kit.T("Untitled session"))
}

// slashed returns a path on the server's computer with forward slashes, regardless of the server's operating system.
func slashed(p string) string {
	if len(p) > 1 && p[1] == ':' || strings.HasPrefix(p, `\\`) {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// baseOf returns the file or folder name from a path on the server's computer.
func baseOf(p string) string {
	return path.Base(slashed(p))
}

// parentOf returns a path's parent folder on the server's computer. A root folder is its own parent.
func parentOf(p string) string {
	up := path.Dir(slashed(p))
	if len(up) == 2 && up[1] == ':' {
		up += "/"
	}
	return up
}

// within reports whether a path is the given folder or is below it.
func within(p, folder string) bool {
	p, folder = slashed(p), strings.TrimSuffix(slashed(folder), "/")
	return p == folder || strings.HasPrefix(p, folder+"/")
}

// noSession shows a message about a missing session, with a button for opening a session.
func noSession(env *kit.Env, said string) element.Node {
	return kit.Empty(said, kit.Action{Label: kit.T("Open a session"), Key: "o", Do: func() { env.Open("resume", "") }})
}
