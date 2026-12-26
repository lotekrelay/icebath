package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsView shows the profile's skills, the skills hub with its taps, the skill bundles, and the skill changes that wait for approval.
func skillsView() View {
	return View{
		Target: "skills", Title: "Skills", About: "Installed skills, the skills hub and its taps, bundles, and skill changes waiting for approval",
		Group: GroupExtend, Words: "hub install uninstall update bundle tap approval pending learn publish snapshot",
		Render: func(open Open) m.Node { return skillsPage(open) },
	}
}

// The skills view's tabs, by their IDs.
const (
	skillsTabInstalled = "installed"
	skillsTabHub       = "hub"
	skillsTabTaps      = "taps"
	skillsTabBundles   = "bundles"
	skillsTabWaiting   = "waiting"
)

// skillsHubSize is how many hub skills the hub tab shows at a time.
const skillsHubSize = 40

// skillsAsked is what the argument the view opens with asks for.
type skillsAsked struct {
	// profile is the profile to act in, and the window's profile when it is empty
	profile string
	// tab is the tab to show, and choose is the key to choose in it
	tab, choose string
	// diff says the argument asks to compare a waiting change with its skill, or a built-in skill with its shipped copy
	diff bool
	// query is the words to search the hub for, and source the hub registry to keep to
	query, source string
	// install is the skill to offer to install, with the name and the category the argument gives it
	install, name, category string
}

// skillsValued are the /skills options that take a value after them.
var skillsValued = []string{"source", "page", "size", "limit", "name", "category", "to", "repo"}

// skillsParse reads what /skills was given: an optional @profile, then one of its verbs with the words after it, a tab, or a skill.
func skillsParse(argument string) skillsAsked {
	var asked skillsAsked
	var words []string
	fields := strings.Fields(argument)
	for n := 0; n < len(fields); n++ {
		word := fields[n]
		switch {
		case strings.HasPrefix(word, "@") && len(words) == 0 && asked.profile == "":
			asked.profile = strings.TrimPrefix(word, "@")
		case strings.HasPrefix(word, "--"):
			option, value, given := strings.Cut(strings.TrimPrefix(word, "--"), "=")
			if !given && slices.Contains(skillsValued, option) && n+1 < len(fields) {
				n++
				value = fields[n]
			}
			switch option {
			case "source":
				asked.source = value
			case "name":
				asked.name = value
			case "category":
				asked.category = value
			}
		default:
			words = append(words, word)
		}
	}
	if len(words) == 0 {
		return asked
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch verb {
	case skillsTabInstalled, "list", "show", "enable", "disable", "check", "update", "audit", "uninstall", "reset", "modified",
		"list-modified", "trust", "untrust", "opt-out", "opt-in", "repair-official", "publish", "snapshot":
		asked.tab, asked.choose = skillsTabInstalled, first
	case skillsTabHub, "browse":
		asked.tab = skillsTabHub
	case "search", "inspect":
		asked.tab, asked.query = skillsTabHub, strings.Join(rest, " ")
	case "install":
		asked.tab, asked.install = skillsTabHub, first
	case skillsTabTaps, "tap":
		asked.tab = skillsTabTaps
		if len(rest) > 1 {
			asked.choose = rest[1]
		}
	case skillsTabBundles, "bundle":
		asked.tab, asked.choose = skillsTabBundles, first
	case skillsTabWaiting, "pending", "approve", "apply", "reject", "deny", "drop", "approval", "mode":
		asked.tab, asked.choose = skillsTabWaiting, first
	case "diff":
		asked.tab, asked.choose, asked.diff = skillsTabInstalled, first, true
	default:
		asked.tab, asked.choose = skillsTabInstalled, words[0]
	}
	return asked
}

// skillsFrame is what the skills view gives each of its tabs.
type skillsFrame struct {
	// open is how the view was opened, and asked is what its argument asks for
	open  Open
	asked skillsAsked
	// scope is the profile and the folder the view acts in
	scope *skillsv1.Scope
	// page is the frame around the tab: the title, the tabs and the way back
	page kit.PageProps
	// choose is the key to choose when the tab opens, and install is the skill the hub tab offers to install when it opens
	choose, install string
	// listed are the profile's skills, and waiting the skill changes that wait for approval
	listed  kit.Load[*skillsv1.ListResponse]
	waiting kit.Load[*skillsv1.WaitingResponse]
	// show switches to a tab with an item chosen in it
	show func(tab, choose string)
}

// skillsJump is the tab the skills view shows, the item it chooses there, the skill it offers to install there, and how often the user
// was sent somewhere, which opens the tab again with the item chosen.
type skillsJump struct {
	tab, choose, install string
	n                    int
	// from is where the user was before an action sent them here, and where the way back goes. A switch of tab leaves it nil
	from *skillsJump
}

// skillsPage draws the skills view: the tab the user chose, under one frame with the tabs.
var skillsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	link := kit.UseLink(c)
	asked := skillsParse(open.Argument)
	dir := ""
	if link.Reach.Local || link.Reach.Server == "" {
		dir = app.Folder
	}
	scope := &skillsv1.Scope{Profile: asked.profile, Directory: dir}
	jump, setJump := m.UseState(c, skillsJump{tab: cmp.Or(asked.tab, skillsTabInstalled), choose: asked.choose, install: asked.install})
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.ListResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).List(ctx, &skillsv1.ListRequest{Scope: scope, Surface: icebath.KindTUI})
	}, []string{"skills"}, asked.profile, dir)
	waiting := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.WaitingResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Waiting(ctx, &skillsv1.WaitingRequest{Scope: scope})
	}, []string{"skills"}, asked.profile, dir)
	// The diff the argument asks for is a waiting change when one of them has its ID, and a built-in skill otherwise.
	m.UseEffect(c, func() m.Cleanup {
		if asked.diff && waiting.Ready && slices.ContainsFunc(waiting.Value.GetWrites(), func(write *skillsv1.Waiting) bool {
			return write.GetId() == asked.choose
		}) {
			setJump(skillsJump{tab: skillsTabWaiting, choose: asked.choose, n: jump.n + 1})
		}
		return nil
	}, waiting.Ready)

	show := func(tab, choose string) {
		setJump(skillsJump{tab: tab, choose: choose, n: jump.n + 1, from: &skillsJump{tab: jump.tab, choose: jump.choose, from: jump.from}})
	}
	// The way back leaves a tab an action sent the user to for the tab they came from, and leaves the view from anywhere else.
	back := open.Close
	if jump.from != nil {
		back = func() {
			before := *jump.from
			before.n = jump.n + 1
			setJump(before)
		}
	}
	tabs := []kit.Tab{
		{ID: skillsTabInstalled, Title: w.T("Installed"), Count: len(listed.Value.GetSkills())},
		{ID: skillsTabHub, Title: w.T("Hub")},
		{ID: skillsTabTaps, Title: w.T("Taps")},
		{ID: skillsTabBundles, Title: w.T("Bundles")},
		{ID: skillsTabWaiting, Title: w.T("Waiting"), Count: len(waiting.Value.GetWrites())},
	}
	frame := skillsFrame{
		open: open, asked: asked, scope: scope, choose: jump.choose, install: jump.install, listed: listed, waiting: waiting, show: show,
		page: kit.PageProps{Title: w.T("Skills"), Tabs: tabs, Tab: jump.tab, Close: back,
			OnTab: func(id string) { setJump(skillsJump{tab: id, n: jump.n + 1}) }},
	}
	if asked.profile != "" {
		frame.page.Title = w.T("Skills in %s", asked.profile)
	}
	var body m.Node
	switch jump.tab {
	case skillsTabHub:
		body = skillsHubTab(frame)
	case skillsTabTaps:
		body = skillsTapsTab(frame)
	case skillsTabBundles:
		body = skillsBundlesTab(frame)
	case skillsTabWaiting:
		body = skillsWaitingTab(frame)
	default:
		body = skillsInstalledTab(frame)
	}
	return m.Fragment(body).Key(jump.tab + ":" + strconv.Itoa(jump.n))
})

// skillsAt returns the time a timestamp gives, and the zero time for a timestamp that was never set.
func skillsAt(stamp *timestamppb.Timestamp) time.Time {
	if stamp.GetSeconds() == 0 && stamp.GetNanos() == 0 {
		return time.Time{}
	}
	return kit.At(stamp)
}

// skillsWhen returns the date and the time a timestamp gives, and nothing when the timestamp was never set.
func skillsWhen(w *lang.Language, stamp *timestamppb.Timestamp) string {
	at := skillsAt(stamp)
	if at.IsZero() {
		return ""
	}
	return w.When(at)
}

// skillsOn reports whether a skill is on in this window: on everywhere, and not turned off for this kind of client.
func skillsOn(skill *skillsv1.Skill) bool {
	return skill.GetEssential() || skill.GetEnabled() && !slices.Contains(skill.GetDisabledOn(), icebath.KindTUI)
}

// skillsOwns reports whether a skill declared the setting: by the name that loads the skill, or by the last part of that name.
func skillsOwns(skill, declared string) bool {
	if declared == "" {
		return false
	}
	short := skill
	if at := strings.LastIndexAny(short, "/:"); at >= 0 {
		short = short[at+1:]
	}
	return declared == skill || declared == short
}

// skillsHome returns a path the user typed on this computer with a leading "~" read as their home folder, and a relative path read
// from folder. When local is false, it returns the trimmed path untouched for the remote host.
func skillsHome(path, folder string, local bool) string {
	path = strings.TrimSpace(path)
	if path == "" || !local {
		return path
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	if !filepath.IsAbs(path) && folder != "" {
		path = filepath.Join(folder, path)
	}
	return filepath.Clean(path)
}

// skillsRead shows something to read in a dialog.
func skillsRead(nav kit.Nav, title, prose string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Show(kit.ShowProps{Title: title, Prose: prose, Close: close})
	})
}

// skillsTell tells the user a sentence the server said about a change to their skills.
func skillsTell(app *core.App, tone core.Tone, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: tone, Title: app.Words.Get().T("Skills"), Text: text})
	}
}

// skillsReceive reads a hub stream to its end, giving each line to tell, and returns the stream's final message. cut is the sentence
// to fail with when the stream ends before its final message.
func skillsReceive[T interface {
	GetLine() *skillsv1.Line
	GetDone() bool
}](receive func() (T, error), tell func(*skillsv1.Line), cut string) (T, error) {
	var none T
	for {
		answer, err := receive()
		if errors.Is(err, io.EOF) {
			return none, errors.New(cut)
		}
		if err != nil {
			return none, err
		}
		if line := answer.GetLine(); strings.TrimSpace(line.GetText()) != "" {
			tell(line)
		}
		if answer.GetDone() {
			return answer, nil
		}
	}
}

// skillsCut is the sentence a hub task fails with when its stream ends before it said how the task went.
func skillsCut(w *lang.Language) string {
	return w.T("The server ended the task before it said how the task went.")
}

// skillsSynced words what syncing the built-in skills did, in Markdown lines.
func skillsSynced(w *lang.Language, synced *skillsv1.Synced) []string {
	if synced == nil {
		return nil
	}
	var lines []string
	for _, part := range []struct {
		title string
		names []string
	}{
		{w.T("Added"), synced.GetCopied()}, {w.T("Updated"), synced.GetUpdated()}, {w.T("Kept with your edits"), synced.GetModified()},
		{w.T("Moved to their new folders"), synced.GetRelocated()}, {w.T("Removed upstream"), synced.GetCleaned()},
		{w.T("Skipped by the curator"), synced.GetSuppressed()}, {w.T("Left to shared folders"), synced.GetDeferred()},
		{w.T("Recorded as hub installs"), synced.GetBackfilled()},
	} {
		if len(part.names) > 0 {
			lines = append(lines, "- "+part.title+": "+w.List(part.names...))
		}
	}
	if total := synced.GetTotal(); total > 0 {
		lines = append(lines, "- "+w.T("Built-in skills checked: %s, %s unchanged", w.Number(total), w.Number(synced.GetSkipped())))
	}
	for _, problem := range synced.GetProblems() {
		lines = append(lines, "- "+problem)
	}
	return lines
}
