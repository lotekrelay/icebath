package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	uninstallv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/proc"
)

// uninstallView is the removal of icebath from the server's computer: its program, some profiles' data, or both.
func uninstallView() View {
	return View{
		Target: "uninstall", Title: "Uninstall", About: "Removes icebath or profile data from the server's computer, after showing the whole plan",
		Group: GroupSystem, Words: "remove delete wipe erase clean",
		Render: func(open Open) m.Node { return uninstallPage(open) },
	}
}

// The ways an uninstall goes, in the server's words.
const (
	uninstallProgram    = "program"
	uninstallEverything = "everything"
	uninstallData       = "data"
)

// uninstallScope is what the user chose to remove: a way, and the profiles that lose their data, every profile when there are none.
type uninstallScope struct {
	// mode is the way the uninstall goes
	mode string
	// profiles are the profiles that lose their data, joined by NUL characters, and empty to mean every profile
	profiles string
}

// uninstallPage shows an uninstall's whole plan before anything is removed, and runs it once the user types the word the plan asks for.
var uninstallPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	first := uninstallRead(open.Argument)
	chosen, setChosen := m.UseState(c, first.scope)
	asked := m.UseRef(c, false)
	pid, start := uninstallCaller(link.Reach.Server, link.Reach.Local)
	plan := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*uninstallv1.PlanResponse, error) {
		return uninstallv1connect.NewUninstallServiceClient(conn).Plan(ctx, &uninstallv1.PlanRequest{Scope: uninstallAsk(chosen), Pid: pid,
			Start: start})
	}, nil, chosen)

	answer := plan.Value
	computer := cmp.Or(answer.GetComputer(), w.T("the server's computer"))
	picked := uninstallPicked(chosen)

	// runIt runs the plan the window was shown, with the word the user typed, and tells what each step removed.
	runIt := func(confirm string) {
		scope := answer.GetScope()
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: w.T("Uninstalling from %s", computer), Close: close, Done: plan.Reload,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					stream, err := uninstallv1connect.NewUninstallServiceClient(conn).Run(ctx, &uninstallv1.RunRequest{Scope: scope, Confirm: confirm,
						Pid: pid, Start: start, RequestId: uuid.NewString()})
					if err != nil {
						return "", err
					}
					defer stream.Close()
					var account *uninstallv1.Account
					for {
						event, err := stream.Receive()
						if errors.Is(err, io.EOF) {
							break
						}
						if err != nil {
							if account != nil {
								break
							}
							return "", err
						}
						switch kind := event.GetKind().(type) {
						case *uninstallv1.Event_Step:
							tell(kit.OneLine(kind.Step))
						case *uninstallv1.Event_Done:
							tell(uninstallDone(w, kind.Done))
						case *uninstallv1.Event_Account:
							account = kind.Account
							for _, note := range account.GetNotes() {
								tell(kit.OneLine(note))
							}
						}
					}
					return uninstallEnd(w, account), nil
				}})
		})
	}
	// confirm asks the user to type the word the plan names before anything is removed.
	confirm := func(typed string) {
		word := answer.GetConfirm()
		about := w.T("This removes what the plan lists from %s. Type %s to go ahead.", computer, word)
		if !answer.GetLocal() {
			about = w.T("This removes what the plan lists from %s, the server's computer, not from the computer this window runs on. Type %s "+
				"to go ahead.", computer, word)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Uninstall from %s?", computer), About: about, Hint: word, Value: typed,
				Action: w.As("verb", "Uninstall"), Close: close,
				Submit: func(_ context.Context, value string) error {
					if strings.TrimSpace(value) != word {
						return errors.New(w.T("Type %s exactly to uninstall.", word))
					}
					runIt(word)
					return nil
				}})
		})
	}
	profiles := func() {
		options := make([]kit.Option, 0, len(answer.GetProfiles()))
		for n, name := range answer.GetProfiles() {
			badge := ""
			if n == 0 {
				badge = w.T("default")
			}
			options = append(options, kit.Option{Value: name, Title: name, Badge: badge})
		}
		marked := picked
		if len(marked) == 0 {
			marked = answer.GetProfiles()
		}
		mode := chosen.mode
		nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: w.T("Profiles to remove data from"), Options: options, Chosen: marked, Action: w.As("verb", "Plan"),
				Close: close, About: w.T("Each profile you mark loses its data. Marking all of them also deletes what the profiles share."),
				Submit: func(_ context.Context, values []string) error {
					if len(values) == 0 {
						return errors.New(w.T("Mark at least one profile."))
					}
					if len(values) == len(answer.GetProfiles()) {
						values = nil
					}
					setChosen(uninstallScope{mode: mode, profiles: strings.Join(values, "\x00")})
					return nil
				}})
		})
	}

	// The view opens the confirmation once when /uninstall --confirm opened it.
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !plan.Ready {
			return nil
		}
		asked.Current = true
		if first.confirm != "" && len(answer.GetItems()) > 0 {
			confirm(first.confirm)
		}
		return nil
	}, plan.Ready)

	goes := 0
	for _, item := range answer.GetItems() {
		if item.GetGoes() {
			goes++
		}
	}
	data := chosen.mode != uninstallProgram
	acts := []kit.Action{
		{Key: "d", Title: w.T("uninstall"), Danger: true, Main: true, Run: func() { confirm("") },
			Off: cmp.Or(off(!plan.Ready || plan.Loading, w.T("The plan is still being made.")), off(goes == 0, w.T("This plan removes nothing.")))},
		{Key: "p", Title: w.T("profiles"), Run: profiles,
			Off: off(!data || len(answer.GetProfiles()) == 0, w.T("Profiles matter only when data goes too."))},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("uninstall") }},
		{Key: "R", Title: w.T("refresh"), Run: plan.Reload},
	}

	var body []m.Node
	title, about := uninstallWay(w, chosen.mode)
	body = append(body, kit.Heading(th, title, about))
	switch {
	case !plan.Ready && plan.Problem != "":
		body = append(body, kit.Items(th, core.ToneError, plan.Problem))
	case !plan.Ready:
		body = append(body, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	default:
		if plan.Problem != "" {
			body = append(body, kit.Items(th, core.ToneError, plan.Problem))
		}
		body = append(body, uninstallPlan(th, w, answer, computer, picked, data)...)
		body = append(body, kit.Quiet(th, w.T("Nothing is removed until you confirm by typing %s.", answer.GetConfirm())))
		body = append(body, kit.Buttons("uninstall-act", acts[:2]...))
	}

	note := ""
	if plan.Ready {
		note = w.N(goes, "%d item goes", "%d items go", goes)
	}
	tabs := make([]kit.Tab, 0, 3)
	for _, mode := range []string{uninstallProgram, uninstallEverything, uninstallData} {
		name, _ := uninstallWay(w, mode)
		tabs = append(tabs, kit.Tab{ID: mode, Title: name})
	}
	return kit.Page(kit.PageProps{Title: w.As("noun", "Uninstall"), Note: note, Close: open.Close, Actions: acts, Busy: plan.Loading && plan.Ready,
		Tabs: tabs, Tab: chosen.mode, OnTab: func(id string) { setChosen(uninstallScope{mode: id, profiles: chosen.profiles}) }},
		kit.Scroll("uninstall", body...))
})

// uninstallOpening is what the /uninstall words ask the view for: the scope to plan, and the word the user already typed to
// confirm it.
type uninstallOpening struct {
	// scope is the scope to plan
	scope uninstallScope
	// confirm is the word after --confirm, empty when none was given
	confirm string
}

// uninstallRead reads the scope and the confirmation word from the /uninstall words: a way, @profile names and --confirm.
func uninstallRead(argument string) uninstallOpening {
	opening := uninstallOpening{scope: uninstallScope{mode: uninstallProgram}}
	var profiles []string
	words := strings.Fields(argument)
	for n := 0; n < len(words); n++ {
		word := words[n]
		switch lower := strings.ToLower(word); {
		case lower == uninstallProgram || lower == uninstallEverything || lower == uninstallData:
			opening.scope.mode = lower
		case strings.HasPrefix(lower, "--confirm="):
			opening.confirm = word[len("--confirm="):]
		case lower == "--confirm" && n+1 < len(words):
			n++
			opening.confirm = words[n]
		case strings.HasPrefix(word, "@") && len(word) > 1:
			profiles = append(profiles, word[1:])
		}
	}
	if opening.scope.mode != uninstallProgram {
		opening.scope.profiles = strings.Join(profiles, "\x00")
	}
	return opening
}

// uninstallAsk returns the scope a plan request names for what the user chose.
func uninstallAsk(chosen uninstallScope) *uninstallv1.Scope {
	scope := &uninstallv1.Scope{Mode: chosen.mode}
	if chosen.mode == uninstallProgram {
		return scope
	}
	if profiles := uninstallPicked(chosen); len(profiles) > 0 {
		scope.Profiles = profiles
	} else {
		scope.EveryProfile = true
	}
	return scope
}

// uninstallPicked returns the profiles the user picked, none meaning every profile.
func uninstallPicked(chosen uninstallScope) []string {
	if chosen.profiles == "" {
		return nil
	}
	return strings.Split(chosen.profiles, "\x00")
}

// uninstallCaller returns this client's process and the time it started, which a plan names for a client that reaches the server's
// computer with the server password from that computer. It returns zeros otherwise: the server knows a client in its own process or
// with a ticket, and a client on another computer has no process there.
func uninstallCaller(server string, local bool) (pid, start int64) {
	if server == "" || local || !uninstallLoopback(server) {
		return 0, 0
	}
	own := os.Getpid()
	started, ok := proc.StartTime(own)
	if !ok {
		return 0, 0
	}
	return int64(own), started
}

// uninstallLoopback reports whether address reaches a server on this computer.
func uninstallLoopback(address string) bool {
	host := address
	if parsed, err := url.Parse(address); err == nil && parsed.Host != "" {
		host = parsed.Hostname()
	} else if name, _, err := net.SplitHostPort(address); err == nil {
		host = name
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// uninstallWay returns the client's name for a way to uninstall, and what it removes.
func uninstallWay(w *lang.Language, mode string) (string, string) {
	switch mode {
	case uninstallEverything:
		return w.T("Program and data"), w.T("Removes icebath together with profile data.")
	case uninstallData:
		return w.T("Data only"), w.T("Deletes profile data and keeps icebath installed.")
	}
	return w.T("Program only"), w.T("Removes icebath and keeps every profile's data.")
}

// uninstallLine says what an item is and where it is, with the profile it belongs to.
func uninstallLine(w *lang.Language, item *uninstallv1.Item) string {
	line := kit.OneLine(item.GetTitle())
	if where := kit.OneLine(item.GetWhere()); where != "" {
		line = w.T("%s: %s", line, kit.Tilde(where))
	}
	// A place that is the profile, or lies in the profile's own folder, already shows the profile.
	if profile, where := item.GetProfile(), item.GetWhere(); profile != "" && where != profile && filepath.Base(where) != profile {
		line = w.T("%s, profile %s", line, profile)
	}
	return line
}

// uninstallPlan draws the whole plan: on which computer, for which profiles, and every item it stops, removes and keeps.
func uninstallPlan(th m.Theme, w *lang.Language, plan *uninstallv1.PlanResponse, computer string, picked []string, data bool) []m.Node {
	var parts []m.Node
	if !plan.GetLocal() {
		parts = append(parts, kit.Items(th, core.ToneWarn, w.T("This window runs on another computer. The uninstall removes icebath from %s, "+
			"the server's computer, and leaves this computer alone.", computer)))
	}
	if plan.GetHere() {
		parts = append(parts, kit.Items(th, core.ToneWarn, w.T("This window runs inside the server, so it closes once the uninstall stops "+
			"the server.")))
	}
	whose := ""
	switch {
	case !data:
	case plan.GetScope().GetEveryProfile() || len(picked) == 0:
		whose = w.T("Every profile, and the data they share")
	default:
		whose = w.List(plan.GetScope().GetProfiles()...)
	}
	caller := ""
	if plan.GetCaller() > 0 {
		caller = w.T("Process %d, which the uninstall leaves running until you close it", plan.GetCaller())
	}
	parts = append(parts, kit.Facts([]kit.Fact{
		{Name: w.T("Computer"), Value: computer},
		{Name: w.T("Profiles"), Value: whose},
		{Name: w.T("This client"), Value: caller},
		{Name: w.T("Word to type"), Value: plan.GetConfirm(), Code: true},
	}))
	var stops, removes, keeps []string
	for _, item := range plan.GetItems() {
		line := uninstallLine(w, item)
		switch {
		case item.GetGoes() && item.GetRuns():
			stops = append(stops, line)
		case item.GetGoes():
			removes = append(removes, line)
		default:
			if kept := kit.OneLine(item.GetKept()); kept != "" {
				keeps = append(keeps, w.T("%s. %s", line, kept))
			} else {
				keeps = append(keeps, line)
			}
		}
	}
	if len(stops) > 0 {
		parts = append(parts, kit.Part(th, w.T("Stops and removes"), kit.Items(th, core.ToneError, stops...)))
	}
	if len(removes) > 0 {
		parts = append(parts, kit.Part(th, w.T("Removes"), kit.Items(th, core.ToneWarn, removes...)))
	}
	if len(keeps) > 0 {
		parts = append(parts, kit.Part(th, w.T("Keeps"), kit.Items(th, core.ToneGood, keeps...)))
	}
	if len(plan.GetItems()) == 0 {
		parts = append(parts, kit.Quiet(th, w.T("This plan finds nothing to remove.")))
	}
	return parts
}

// uninstallDone says how a running uninstall did with one item.
func uninstallDone(w *lang.Language, done *uninstallv1.Done) string {
	line := kit.OneLine(done.GetTitle())
	if where := kit.OneLine(done.GetWhere()); where != "" {
		line = w.T("%s: %s", line, kit.Tilde(where))
	}
	var outcome string
	switch done.GetOutcome() {
	case "stopped":
		outcome = w.T("Stopped")
	case "removed":
		outcome = w.T("Removed")
	case "later":
		outcome = w.T("Removed once the server stops")
	case "kept":
		outcome = w.T("Kept")
	case "failed":
		outcome = w.T("Failed")
	}
	line = w.T("%s, %s", cmp.Or(outcome, done.GetOutcome()), line)
	if why := kit.OneLine(done.GetWhy()); why != "" {
		line = w.T("%s. %s", line, why)
	}
	return line
}

// uninstallEnd says how the uninstall ended: what stays to clean up later, and that the server or this window stops now.
func uninstallEnd(w *lang.Language, account *uninstallv1.Account) string {
	if account == nil {
		return w.T("The uninstall ended.")
	}
	failed := slices.ContainsFunc(account.GetDone(), func(done *uninstallv1.Done) bool { return done.GetOutcome() == "failed" })
	said := []string{w.T("The uninstall finished.")}
	if failed {
		said = []string{w.T("The uninstall finished, and some items could not be removed.")}
	}
	if later := account.GetLater(); later != "" {
		said = append(said, w.T("Locked files are removed once the server stops, and the cleanup writes its log to %s.", kit.Tilde(later)))
	}
	switch {
	case account.GetHere():
		said = append(said, w.T("This window closes with the server now."))
	case account.GetEnds():
		said = append(said, w.T("The icebath server stops now."))
	}
	return strings.Join(said, " ")
}
