// Package hooks is the Hooks page of the Toolbox: the commands, folders and webhooks that run when something happens, whether they may run,
// what they did last, and NeMo Relay.
package hooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"path"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "hooks", Title: "Hooks", Aliases: []string{"shell hooks", "outbound webhooks", "nemo relay", "events"},
		Targets: []string{"nemorelay"},
		Areas:   []string{"hooks", "nemo_relay"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at := kit.UseTabs(c, v, "hooks", func(v shell.Visit) string {
		if v.Target == "nemorelay" {
			return "relay"
		}
		return "hooks"
	})
	return ui.Parts("Hooks", at,
		ui.Part{ID: "hooks", Label: "Hooks", Content: kit.Tab("hooks", hookList(v))},
		ui.Part{ID: "relay", Label: "NeMo Relay", Content: relay()},
		settingsform.Part("hooks", v))
})

// entry is a row of the page: a shell hook, a hook folder or a webhook.
type entry struct {
	hook    *hooksv1.Hook
	folder  *hooksv1.Folder
	webhook *hooksv1.Webhook
}

func (e entry) key() string {
	switch {
	case e.hook != nil:
		return "hook:" + e.hook.GetEvent() + "\x00" + e.hook.GetCommand()
	case e.folder != nil:
		return "folder:" + e.folder.GetName()
	}
	return "webhook:" + e.webhook.GetKey()
}

func (e entry) name() string {
	switch {
	case e.hook != nil:
		return kit.Plain(short(e.hook.GetCommand()))
	case e.folder != nil:
		return kit.Plain(e.folder.GetTitle())
	}
	return kit.Plain(e.webhook.GetLabel())
}

// short is a command without the folders its program is in, which would take the whole row. The detail has all of it.
func short(command string) string {
	words, err := strs.Shell(command)
	if err != nil || len(words) == 0 {
		return command
	}
	words[0] = path.Base(words[0])
	return strs.Quote(words...)
}

// events are the names of the events that run it.
func (e entry) events() []string {
	switch {
	case e.hook != nil:
		return []string{e.hook.GetEvent()}
	case e.folder != nil:
		return e.folder.GetEvents()
	}
	return e.webhook.GetEvents()
}

// pending reports whether it waits for the person to allow it.
func (e entry) pending() bool { return e.hook.GetPending() || e.folder.GetPending() }

func (e entry) last() *hooksv1.LastRun { return cmp.Or(e.hook.GetLast(), e.folder.GetLast()) }

// stands says how it stands, with the word of the server.
func (e entry) stands() (ui.State, string) {
	at, word := ui.Good, cmp.Or(e.hook.GetState(), e.folder.GetState(), e.webhook.GetState())
	failing := e.hook.GetFailing() || e.folder.GetFailing()
	switch {
	case e.folder.GetProblem() != "":
		at = ui.Failed
	case e.folder.GetOff():
		at = ui.Off
	case e.hook != nil && !e.hook.GetRunnable():
		at, word = ui.Failed, "Cannot start"
	case e.folder != nil && !e.folder.GetPresent():
		at, word = ui.Failed, "Its command is missing"
	case failing:
		at, word = ui.Failed, "Keeps failing"
	case e.pending(), e.webhook.GetPaused():
		at = ui.Attention
	case e.hook.GetChanged(), e.folder.GetChanged():
		at = ui.Attention
	case e.last().GetOutcome() == "failed", e.last().GetOutcome() == "timed_out":
		at, word = ui.Attention, "Failed last time"
	}
	return at, word
}

// trouble is why it does not run as it should.
func (e entry) trouble() string {
	return kit.Plain(cmp.Or(e.folder.GetProblem(), e.hook.GetUnrunnable(), e.webhook.GetPausedBy()))
}

// entries puts what needs the person or does not work first, then the hooks, the folders and the webhooks.
func entries(all *hooksv1.ListResponse) []entry {
	var items []entry
	for _, h := range all.GetHooks() {
		items = append(items, entry{hook: h})
	}
	for _, f := range all.GetFolders() {
		items = append(items, entry{folder: f})
	}
	for _, w := range all.GetWebhooks() {
		items = append(items, entry{webhook: w})
	}
	slices.SortStableFunc(items, func(a, b entry) int { return cmp.Compare(a.rank(), b.rank()) })
	return items
}

func (e entry) rank() int {
	if at, _ := e.stands(); at == ui.Failed || at == ui.Attention {
		return 0
	}
	switch {
	case e.hook != nil:
		return 1
	case e.folder != nil:
		return 2
	}
	return 3
}

// headings name the ranks of the entries.
var headings = [...]string{"Needs you", "Shell hooks", "Hook folders", "Webhooks"}

// points returns what the server says about each event by its name.
func points(all *hooksv1.ListResponse) map[string]*hooksv1.Point {
	by := make(map[string]*hooksv1.Point, len(all.GetDescribed()))
	for _, p := range all.GetDescribed() {
		by[p.GetName()] = p
	}
	return by
}

// when names the events that run an entry, by their titles, with the tools they are about.
func when(by map[string]*hooksv1.Point, e entry) string {
	var said []string
	for _, name := range e.events() {
		said = append(said, kit.Plain(cmp.Or(by[name].GetTitle(), name)))
	}
	text := strings.Join(said, ", ")
	if tools := cmp.Or(e.hook.GetMatcherWords(), e.webhook.GetMatcherWords()); tools != "" {
		text += ", " + kit.Plain(tools)
	}
	return text
}

// form is the dialog that is open: what it does, and the key of the entry it is about.
type form struct{ does, key string }

const (
	adds   = "add"
	edits  = "edit"
	allows = "allow" // An empty key allows everything that waits.
	tests  = "test"
	checks = "check" // An empty key checks every shell hook.
)

// target is what an action works on.
type target struct{ kind, name, event string }

func targetOf(e entry) target {
	switch {
	case e.hook != nil:
		return target{"hook", e.hook.GetCommand(), e.hook.GetEvent()}
	case e.folder != nil:
		return target{kind: "folder", name: e.folder.GetName()}
	}
	return target{kind: "webhook", name: e.webhook.GetKey()}
}

// switching turns a hook folder on or off.
type switching struct {
	name string
	on   bool
}

var hookList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words := link.Words(c)
	at, open := state.UseState(c, form{})
	all := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*hooksv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowHooks(ctx, nil, emit, opts).Wait()
	})
	now, ready := all.Value()
	items, by := entries(now), points(now)

	revoke := link.Do(c, link.Act[target]{Name: "Take back the approval", Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		client := hooksv1connect.NewHooksServiceClient(conn)
		var done *hooksv1.ChangeResponse
		var err error
		if t.kind == "folder" {
			done, err = client.RevokeFolder(ctx, &hooksv1.FolderRequest{Name: t.name})
		} else {
			done, err = client.Revoke(ctx, &hooksv1.RevokeRequest{Event: t.event, Command: t.name})
		}
		return changed(done), err
	}})
	turn := link.Do(c, link.Act[switching]{Name: "Turn the folder on or off", Call: func(ctx context.Context, conn link.Conn, s switching) (link.Outcome, error) {
		done, err := hooksv1connect.NewHooksServiceClient(conn).SwitchFolder(ctx, &hooksv1.SwitchFolderRequest{Name: s.name, On: s.on})
		return changed(done), err
	}})
	remove := link.Do(c, link.Act[target]{Name: "Remove", Ask: func(t target) *link.Question {
		if t.kind == "webhook" {
			return &link.Question{Title: "Remove this webhook?", Text: "Nothing is sent to it any more. " + label(items, t), Yes: "Remove", Danger: true}
		}
		return &link.Question{Title: "Remove this hook?", Text: "It leaves the settings, and its approval with it. The program itself stays.\n" + kit.Plain(t.name), Yes: "Remove", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		client := hooksv1connect.NewHooksServiceClient(conn)
		var done *hooksv1.ChangeResponse
		var err error
		if t.kind == "webhook" {
			done, err = client.RemoveWebhook(ctx, &hooksv1.RemoveWebhookRequest{Key: t.name, RequestId: rand.Text()})
		} else {
			done, err = client.Remove(ctx, &hooksv1.RemoveRequest{Event: t.event, Command: t.name, RequestId: rand.Text()})
		}
		return changed(done), err
	}})

	aim := kit.UseAim(c, v, ready, func(words string) (string, string) {
		for _, e := range items {
			if t := targetOf(e); t.name == words || t.event != "" && t.event+"\x00"+t.name == words {
				return e.key(), e.name()
			}
		}
		return "", ""
	})
	add := ui.Can("Add a hook", "a", func() { open(form{does: adds}) })
	page := []ui.Command{add}
	if now.GetPending() > 0 {
		page = append([]ui.Command{ui.Can("Allow all waiting", "shift+y", func() { open(form{does: allows}) })}, page...)
	}
	if len(now.GetHooks()) > 0 {
		page = append(page, ui.Can("Check all", "shift+c", func() { open(form{does: checks}) }))
	}
	page = append(page, ui.UseInBrowser(c, "Webhooks", "w", "hooks", ""))

	shut := func() { open(form{}) }
	about := entry{}
	if i := slices.IndexFunc(items, func(e entry) bool { return e.key() == at.key }); i >= 0 {
		about = items[i]
	}
	var dialog element.Node
	switch {
	case at.does == adds:
		dialog = hookForm(formProps{listing: now, shut: shut, made: func(event, command string) { aim(event + "\x00" + command) }})
	case at.does == edits && about.hook != nil:
		dialog = hookForm(formProps{listing: now, hook: about.hook, shut: shut, made: func(string, string) {}})
	case at.does == allows:
		waiting := slices.DeleteFunc(slices.Clone(items), func(e entry) bool {
			return !e.pending() && !(e.key() == at.key && e.allowable()) || at.key != "" && e.key() != at.key
		})
		dialog = allowing(allowProps{all: waiting, by: by, every: at.key == "", shut: shut})
	case at.does == tests && at.key != "" && about != entry{}:
		dialog = testing(testProps{entry: about, by: by, shut: shut})
	case at.does == checks:
		dialog = checking(checkProps{hook: about.hook, by: by, shut: shut})
	}
	return element.Fragment(ui.Show(all, func(all *hooksv1.ListResponse) element.Node {
		var bar []element.Node
		if len(items) > 0 { // An empty list offers to add one by itself.
			bar = []element.Node{ui.Buttons(false, page...)}
		}
		return ui.Page(bar, notes(all), ui.Browse(ui.Browser[entry]{Label: "Hooks", Items: items, Key: entry.key,
			Group: func(e entry) string { return headings[e.rank()] },
			Row: func(e entry) ui.Row {
				mark, word := e.stands()
				return ui.Row{State: mark, Name: e.name(), About: cmp.Or(e.trouble(), when(by, e)), Status: word}
			},
			Text: func(e entry) string {
				return e.hook.GetCommand() + " " + strings.Join(e.events(), " ") + " " + e.folder.GetCommand() + " " + e.webhook.GetUrl()
			},
			Page: page,
			Commands: func(e entry) []ui.Command {
				does := func(what string) func() { return func() { open(form{what, e.key()}) } }
				t := targetOf(e)
				var all []ui.Command
				if e.allowable() {
					all = append(all, ui.Can("Allow", "y", does(allows)))
				}
				if e.folder.GetOff() {
					all = append(all, ui.Do("Turn on", "o", turn, switching{e.folder.GetName(), true}))
				}
				if e.folder.GetProblem() == "" {
					all = append(all, ui.Can("Test", "t", does(tests)))
				}
				if e.hook != nil {
					all = append(all, ui.Can("Check", "c", does(checks)), ui.Can("Change", "e", does(edits)))
				}
				if e.hook.GetAllowed() || e.folder.GetAllowed() {
					all = append(all, ui.Do("Take back the approval", "x", revoke, t))
				}
				if e.folder != nil && !e.folder.GetOff() {
					all = append(all, ui.Do("Turn off", "o", turn, switching{e.folder.GetName(), false}))
				}
				if e.folder == nil {
					all = append(all, ui.Do("Remove", "d", remove, t))
				}
				return all
			},
			Detail: func(e entry) element.Node { return detail(words, by, e) },
			Empty:  ui.Empty("No hooks", "A hook is a command of yours that runs when something happens, such as before each tool call. It can also stop what is about to happen.", add)}))
	}), dialog)
})

// allowable reports whether the person can allow it: it waits, it changed since they did, or it runs only because everything does.
func (e entry) allowable() bool {
	switch cmp.Or(e.hook.GetApproval(), e.folder.GetApproval()) {
	case hooksv1.Approval_APPROVAL_NOT_ALLOWED, hooksv1.Approval_APPROVAL_CHANGED, hooksv1.Approval_APPROVAL_AUTOMATIC:
		return true
	}
	return false
}

func label(items []entry, t target) string {
	for _, e := range items {
		if targetOf(e) == t {
			return e.name() + "\n" + kit.Plain(e.webhook.GetUrl())
		}
	}
	return kit.Plain(t.name)
}

// changed is how the server says that a change went.
func changed(done *hooksv1.ChangeResponse) link.Outcome {
	out := link.Did(kit.Plain(done.GetSaid()))
	if done.GetRuns() || done.GetUnsaved() {
		out.Tone = link.Warned
	}
	return out
}

// notes says what holds for every hook of the profile.
func notes(all *hooksv1.ListResponse) element.Node {
	var said []element.Node
	if all.GetAcceptAll() {
		said = append(said, ui.Status(ui.Attention, "Automatic approval is on, so every hook runs without being allowed."))
	}
	if !all.GetFoldersOn() && len(all.GetFolders()) > 0 {
		said = append(said, ui.Status(ui.Off, "Hook folders are turned off for this profile, so none of them runs."))
	}
	if len(all.GetIgnored()) > 0 {
		said = append(said, ui.Status(ui.Attention, "These settings hold hooks that never run: "+strings.Join(kit.Plains(all.GetIgnored()), ", ")+"."))
	}
	if len(said) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, said...)
}

func seconds(words *lang.Language, n int32) string {
	if n == 0 {
		return ""
	}
	return words.Span(time.Duration(n) * time.Second)
}

func detail(words *lang.Language, by map[string]*hooksv1.Point, e entry) element.Node {
	var trouble element.Node
	if e.trouble() != "" {
		trouble = ui.Status(ui.Failed, e.trouble())
	}
	var facts kit.Facts
	for _, name := range e.events() {
		p := by[name]
		facts.Add("Runs", cmp.Or(p.GetTitle(), name), p.GetAbout())
	}
	facts.Add("For", cmp.Or(e.hook.GetMatcherWords(), e.webhook.GetMatcherWords()))
	facts.Add("Command", cmp.Or(e.hook.GetCommand(), e.folder.GetCommand()))
	facts.Add("Address", e.webhook.GetUrl())
	facts.Add("What it is for", e.folder.GetDescription())
	facts.Add("Folder", e.folder.GetPath(), map[string]string{"profile": "It belongs to this profile.", "shared": "Every profile has it."}[e.folder.GetFrom()])
	facts.Add("Stops after", seconds(words, cmp.Or(e.hook.GetTimeout(), e.folder.GetTimeout(), e.webhook.GetTimeout())))
	if e.hook.GetBlocking() {
		facts.Add("When it fails", map[bool]string{true: "What it guards is stopped", false: "What it guards goes on"}[e.hook.GetFailClosed()])
	}
	if e.hook.GetUnfired() || len(e.folder.GetUnfired())+len(e.webhook.GetUnfired()) > 0 {
		which := strings.Join(append(slices.Clone(e.folder.GetUnfired()), e.webhook.GetUnfired()...), ", ")
		facts.Mark(ui.Attention, "Never happens here", cmp.Or(which, e.hook.GetEvent()), "Nothing in this icebath sends this event.")
	}
	if e.webhook != nil {
		signed := "Not signed"
		if e.webhook.GetSigned() {
			signed = "Signed"
		}
		facts.Add("Requests", signed)
	}
	if e.webhook == nil {
		mark, _ := e.stands()
		facts.Mark(mark, "Approval", cmp.Or(e.hook.GetState(), e.folder.GetState()), kit.At(words, cmp.Or(e.hook.GetApprovedAt(), e.folder.GetApprovedAt())))
		if e.hook.GetChanged() {
			facts.Mark(ui.Attention, "The script changed", kit.At(words, e.hook.GetChangedNow()), "It still runs. Read it, and allow it again when it is right.")
		}
	}
	for _, note := range e.folder.GetNotes() {
		facts.Add("Note", note)
	}
	return kit.Stack(trouble, ui.Sheet(facts...), lastRun(words, e))
}

// lastRun says what a hook did the last time it ran.
func lastRun(words *lang.Language, e entry) element.Node {
	if e.webhook != nil {
		return nil
	}
	r := e.last()
	if r == nil {
		return kit.Section("Last run", ui.Quiet("It has not run since the server keeps count."))
	}
	var facts kit.Facts
	mark, word := ui.Good, "Worked"
	switch r.GetOutcome() {
	case "failed":
		mark, word = ui.Failed, "Failed"
	case "timed_out":
		mark, word = ui.Failed, "Ran out of time"
	}
	facts.Mark(mark, "Last run", word, kit.At(words, r.GetAt()), "It took "+words.Span(r.GetTook().AsDuration().Round(time.Millisecond))+".")
	facts.Add("Runs so far", words.Number(r.GetRuns()))
	if r.GetFailures() > 0 {
		facts.Mark(ui.Failed, "Failed in a row", words.Number(r.GetFailures()))
	}
	facts.Add("Last failure", r.GetFailure(), kit.At(words, r.GetFailedAt()))
	return ui.Sheet(facts...)
}
