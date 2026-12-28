// Package skills has the views for the agent's skills. The skills view shows the installed skills and their pages, bundles, the hub
// for installing more skills, and the changes that are waiting for an answer. The curator view shows the curator, which maintains
// the skills the agent has written.
package skills

import (
	"context"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "skills", Title: kit.T("Skills"), Group: kit.T("Extensions"),
		About:    kit.T("Manage the agent's skills and find more in the hub"),
		Aliases:  []string{"bundles", "reload-skills"},
		Keywords: []string{"skill", "hub", "bundle", "install", "tap", "publish", "learn"},
		Render:   func(arg string) element.Node { return root(arg) },
	}, {
		ID: "curator", Title: kit.T("Skill curator"), Group: kit.T("Extensions"),
		About:    kit.T("Tidies up the skills the agent has written, with snapshots to restore them"),
		Keywords: []string{"archive", "prune", "stale", "pin", "lock", "snapshot", "rollback"},
		Render:   func(arg string) element.Node { return curatorRoot(arg) },
	}}
}

// Tabs in the skills view.
const (
	tabInstalled = "installed"
	tabHub       = "hub"
	tabHubbed    = "hubbed"
	tabBundles   = "bundles"
	tabWaiting   = "waiting"
	tabSources   = "sources"
	tabBuiltin   = "builtin"
)

// Pages in the skills view. An empty page means the tabs.
const (
	pageSkill   = "skill"
	pageDiff    = "diff"
	pageInspect = "inspect"
	pagePublish = "publish"
)

// Tabs on a skill's page.
const (
	tabText    = "text"
	tabDetails = "details"
	tabChanges = "changes"
)

// place is the user's place in the skills view.
type place struct {
	Page string // One of the pages, or empty to show the tabs
	Tab  string // Initial tab in the view or on a skill's page
	Ref  string // Skill, bundle or change to show, by name or ID
	Only string // Filter for the installed skills, from onlyChoices
	Hub  search // Initial hub search
}

// parse reads the /skills or /bundles argument: a verb with its parameters, or a skill name.
func parse(arg string) place {
	words, options := split(arg)
	if len(words) == 0 {
		return place{Tab: tabInstalled}
	}
	verb, rest := strings.ToLower(words[0]), strings.Join(words[1:], " ")
	first := ""
	if len(words) > 1 {
		first = words[1]
	}
	// skill returns the page for the skill in the argument, or a tab if the argument has no skill name.
	skill := func(tab, otherwise string) place {
		if first == "" {
			return place{Tab: otherwise}
		}
		return place{Page: pageSkill, Tab: tab, Ref: first}
	}
	switch verb {
	case "list":
		at := place{Tab: tabInstalled, Only: options["source"]}
		if at.Only == "all" {
			at.Only = ""
		}
		if _, on := options["enabled-only"]; on || options["enabled"] != "" {
			at.Only = onlyOn
		}
		return at
	case "browse":
		page, _ := strconv.Atoi(options["page"])
		return place{Tab: tabHub, Hub: search{Source: options["source"], Page: max(page, 1), Asked: true}}
	case "search":
		return place{Tab: tabHub, Hub: search{Query: rest, Source: options["source"], Page: 1, Asked: rest != ""}}
	case "install", "inspect":
		if first == "" {
			return place{Tab: tabHub}
		}
		return place{Page: pageInspect, Ref: first}
	case "show", "enable", "disable":
		return skill(tabText, tabInstalled)
	case "check", "update", "audit", "uninstall":
		return skill(tabDetails, tabHubbed)
	case "snapshot":
		return place{Tab: tabHubbed}
	case "reset":
		return skill(tabChanges, tabBuiltin)
	case "diff":
		if first == "" {
			return place{Tab: tabWaiting}
		}
		return place{Page: pageDiff, Ref: first}
	case "publish":
		return place{Page: pagePublish, Ref: first}
	case "trust", "untrust", "tap", "taps":
		return place{Tab: tabSources}
	case "modified", "list-modified", "opt-out", "opt-in", "repair-official":
		return place{Tab: tabBuiltin}
	case "pending", "approve", "apply", "reject", "deny", "drop", "approval", "mode":
		return place{Tab: tabWaiting, Ref: first}
	case "bundles", "bundle":
		if len(words) > 2 {
			first = words[2]
		}
		return place{Tab: tabBundles, Ref: first}
	case "reload-skills", "reload":
		return place{Tab: tabInstalled}
	}
	return place{Page: pageSkill, Tab: tabText, Ref: words[0]}
}

// split returns an argument's words and its options, such as source for "--source hub". Quotes keep words together.
func split(arg string) (words []string, options map[string]string) {
	var all []string
	var word strings.Builder
	quote, open := rune(0), false
	for _, r := range arg {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'' && !open:
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if open {
				all = append(all, word.String())
			}
			word.Reset()
			open = false
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		all = append(all, word.String())
	}
	options = map[string]string{}
	for i := 0; i < len(all); i++ {
		name, option := strings.CutPrefix(all[i], "--")
		if !option {
			words = append(words, all[i])
			continue
		}
		name, value, set := strings.Cut(name, "=")
		if !set && (name == "source" || name == "page" || name == "size" || name == "limit") && i+1 < len(all) {
			i++
			value = all[i]
		}
		options[name] = value
	}
	return words, options
}

// service returns a client for the server's skills.
func service(env *kit.Env) skillsv1connect.SkillsServiceClient {
	return skillsv1connect.NewSkillsServiceClient(env.Conn())
}

// scopeOf returns the folder where a request looks for project skills: the chat session's folder, or the program's folder when the
// server runs on this computer.
func scopeOf(env *kit.Env) *skillsv1.Scope {
	folder := env.Session().Folder
	if folder == "" && icebath.SameComputer(env.Client.Reach().Server) {
		folder = env.Folder
	}
	return &skillsv1.Scope{Directory: folder}
}

// changes counts the changes to the skills, so that every part of both views that shows them fetches them again.
var changes = state.NewStore(0)

// touch records that the skills have changed.
func touch() {
	changes.Update(func(n int) int { return n + 1 })
}

// useAsk is kit.UseQuery for skill data. It fetches again when the skills change, and starts over when the chat's working folder
// changes. The current answer stays visible until the new answer arrives.
func useAsk[R any](c *state.Ctx, fetch func(ctx context.Context) (R, error), deps ...any) kit.Query[R] {
	q := kit.UseQuery(c, fetch, append([]any{kit.UseSession(c).Folder}, deps...)...)
	useTouched(c, q.Reload)
	return q
}

// useTouched calls reload whenever the skills change.
func useTouched(c *state.Ctx, reload func()) {
	now := state.Use(c, changes)
	seen := state.UseRef(c, now)
	state.UseEffect(c, func() state.Cleanup {
		if seen.Current != now {
			seen.Current = now
			reload()
		}
		return nil
	}, state.On(now))
}

// useSignals follows changes that others make to the skills, such as the agent or another window.
func useSignals(c *state.Ctx) {
	env := kit.Use(c)
	profile := kit.UseProfile(c)
	state.UseEffect(c, func() state.Cleanup {
		ctx, stop := context.WithCancel(env.Life())
		env.Client.FollowChanges(ctx, &agentv1.ChangesRequest{Profile: profile, Topics: []string{"skills"}},
			func(*agentv1.Change) { touch() }, icebath.FollowOptions{})
		return stop
	}, state.On(profile))
}

// useSkills fetches the installed skills with their status in this program.
func useSkills(c *state.Ctx) kit.Query[*skillsv1.ListResponse] {
	env := kit.Use(c)
	return useAsk(c, func(ctx context.Context) (*skillsv1.ListResponse, error) {
		return service(env).List(ctx, &skillsv1.ListRequest{Scope: scopeOf(env), Surface: kit.Surface})
	})
}

// root is the skills view. It shows the tabs, or the page for its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parse(arg))
	hub, setHub := state.UseState(c, at.Hub)
	only, setOnly := state.UseState(c, at.Only)
	listed := useSkills(c)
	useSignals(c)

	home := func() { goTo(place{Tab: tabInstalled}) }
	var page element.Node
	switch at.Page {
	case pageSkill:
		page = skillPage(skillProps{name: at.Ref, tab: at.Tab, leave: home})
	case pageDiff:
		page = diffPage(at.Ref)
	case pageInspect:
		page = inspectPage(at.Ref)
	case pagePublish:
		page = publishPage(at.Ref)
	}
	if page != nil {
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("All skills"), Key: "b", Do: home}}},
			component.Col(component.Props{Key: at.Page, Style: kit.Fill}, page))
	}
	return kit.Body(kit.BodyProps{}, kit.Load(listed, func(r *skillsv1.ListResponse) element.Node {
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabInstalled, Label: kit.T("Skills"), Badge: count(len(r.GetSkills())),
				Content: installedTab(installedProps{listed: r, only: only, setOnly: setOnly})},
			kit.Tab{ID: tabHub, Label: kit.T("Hub"), Content: hubTab(hubProps{search: hub, set: setHub})},
			kit.Tab{ID: tabHubbed, Label: kit.T("Updates"), Content: hubbedTab(r)},
			kit.Tab{ID: tabBundles, Label: kit.T("Bundles"), Content: bundlesTab(at.Ref)},
			kit.Tab{ID: tabWaiting, Label: kit.T("Waiting"), Badge: count(int(r.GetWaiting())), Content: waitingTab(at.Ref)},
			kit.Tab{ID: tabSources, Label: kit.T("Sources"), Content: sourcesTab(r)},
			kit.Tab{ID: tabBuiltin, Label: kit.T("Built-in"), Content: builtinTab(r)},
		)
	}))
})
