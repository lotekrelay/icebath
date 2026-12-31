package backups

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// record is what the profile imported so far, and the folders that were put aside after it.
type record struct {
	imports []*migratev1.Imported
	cleaned []*migratev1.Aside
}

// origin is a row of the import list: a place another program keeps its files at, a program that was not found, an import, or a folder
// that was put aside.
type origin struct {
	key, group string
	source     *migratev1.Source
	place      *migratev1.Place
	standing   *migratev1.Standing
	imported   *migratev1.Imported
	aside      *migratev1.Aside
}

const (
	found    = "On this server's computer"
	notFound = "Not found there"
	imported = "Imported"
	putAside = "Put aside"
)

// origins lists what can be imported first, then what was.
func origins(sources []*migratev1.Source, standings []*migratev1.Standing, past record) []origin {
	var here, away, done, aside []origin
	for _, s := range sources {
		for _, p := range s.GetPlaces() {
			o := origin{key: s.GetName() + "\x00" + p.GetPath(), group: found, source: s, place: p}
			for _, st := range standings {
				if st.GetLast().GetSource() == s.GetName() && st.GetLast().GetPlace() == p.GetPath() && st.GetLast().GetState() != "undone" {
					o.standing = st
				}
			}
			here = append(here, o)
		}
		if len(s.GetPlaces()) == 0 {
			away = append(away, origin{key: s.GetName(), group: notFound, source: s})
		}
	}
	for _, i := range slices.Backward(past.imports) {
		done = append(done, origin{key: "import\x00" + i.GetId(), group: imported, imported: i})
	}
	for _, a := range slices.Backward(past.cleaned) {
		aside = append(aside, origin{key: "aside\x00" + a.GetTo(), group: putAside, aside: a})
	}
	return slices.Concat(here, done, away, aside)
}

// where names what an action on a place of another program works on.
type where struct {
	source, title, place string
	anyway               bool
}

func (o origin) where() where {
	return where{source: o.source.GetName(), title: o.source.GetTitle(), place: o.place.GetPath()}
}

// step folds a message of an import or an undo into its progress. The result ends it, and every item that failed is named.
func step(words *lang.Language, now archive.State, m *migratev1.ApplyResponse, verb string) (archive.State, *link.Outcome) {
	now.Doing = verb
	add := func(text string, at ui.State) {
		now.Lines = append(slices.Clip(now.Lines), archive.Line{Text: archive.Clean(text), State: at})
	}
	switch kind := m.GetKind().(type) {
	case *migratev1.ApplyResponse_Line:
		add(kind.Line, ui.Plain)
	case *migratev1.ApplyResponse_Outcome:
		now.Files++
		at := ui.Good
		if kind.Outcome.GetFailed() {
			at = ui.Failed
		}
		add(kind.Outcome.GetTitle()+": "+kind.Outcome.GetSaid(), at)
	case *migratev1.ApplyResponse_Result:
		r, failed := kind.Result, []string(nil)
		for _, l := range now.Lines {
			if l.State == ui.Failed {
				failed = append(failed, l.Text)
			}
		}
		out := link.Outcome{Said: words.N(int(r.GetDone()), "One item is done.", "%d items are done.", int(r.GetDone())), Detail: strings.Join(failed, "\n")}
		if r.GetFailed() > 0 {
			out.Tone = link.Warned
			out.Said += " " + words.N(int(r.GetFailed()), "One item failed.", "%d items failed.", int(r.GetFailed()))
			if r.GetDone() == 0 {
				out.Tone = link.Broke
			}
		}
		if r.GetFolder() != "" {
			out.Next = "What has no place in a profile is kept in " + archive.Clean(r.GetFolder()) + "."
		}
		return now, &out
	}
	return now, nil
}

// imports brings the setup of another agent program into this profile, and takes an import back.
var imports = component.View(func(c *state.Ctx) element.Node {
	words, here := link.Words(c), state.Use(c, ui.Here)
	planned, plan := state.UseState[*migratev1.Ask](c, nil)
	stuck, stick := state.UseState(c, where{})
	sources := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*migratev1.Source, error) {
		all, err := migratev1connect.NewMigrateServiceClient(conn).Sources(ctx, &migratev1.SourcesRequest{})
		return all.GetSources(), err
	})
	past := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.Migrations {
		return w.FollowMigrations(ctx, nil, func(icebath.ListChange[migratev1.Imported]) { changed() }, func(icebath.ListChange[migratev1.Aside]) { changed() }, opts)
	}, func(m *icebath.Migrations) record { return record{m.Imports(), m.Cleaned()} })
	history, _ := past.Value()
	// An import compares anew once it ends, since a comparison made while it ran would count what had not come yet.
	stand := ""
	for _, i := range history.imports {
		stand += i.GetId() + " " + i.GetState() + "\n"
	}
	// Comparing with the other program's files takes a while, so the list shows before it is over.
	standings := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*migratev1.Standing, error) {
		if stand == "" {
			return nil, nil
		}
		all, err := migratev1connect.NewMigrateServiceClient(conn).Imports(ctx, &migratev1.ImportsRequest{Look: true})
		return all.GetImports(), err
	}, stand)
	reload := func() { sources.Reload(); standings.Reload() }

	again := link.Task(c, link.Job[where, archive.State]{Name: "Import again", Inline: true, Done: func(where, link.Outcome) { reload() },
		Run: func(ctx context.Context, w *icebath.Client, p where, tell func(archive.State)) (link.Outcome, error) {
			p.anyway = link.Consented(ctx)
			out, err := link.Drain(func(ctx context.Context, conn link.Conn, p where) (icebath.Stream[migratev1.ApplyResponse], error) {
				return migratev1connect.NewMigrateServiceClient(conn).Again(ctx, &migratev1.AgainRequest{Source: p.source, Place: p.place, Anyway: p.anyway})
			}, func(_ where, now archive.State, m *migratev1.ApplyResponse) (archive.State, *link.Outcome) {
				return step(words, now, m, "Importing what changed")
			})(ctx, w, p, tell)
			if connect.CodeOf(err) == connect.CodeAborted && !p.anyway {
				return link.Outcome{Ask: &link.Question{Title: "Import while " + p.title + " runs?", Text: link.Sentence(err), Yes: "Import anyway"}}, nil
			}
			return out, err
		}})
	undo := link.Task(c, link.Job[string, archive.State]{Name: "Undo the import", Inline: true, Done: func(string, link.Outcome) { reload() },
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Undo this import?", Text: "What the import changed goes back to what it was before. What was changed after the import stays as it is.", Yes: "Undo it", Danger: true}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, id string) (icebath.Stream[migratev1.ApplyResponse], error) {
			return migratev1connect.NewMigrateServiceClient(conn).Undo(ctx, &migratev1.UndoRequest{Id: id})
		}, func(_ string, now archive.State, m *migratev1.ApplyResponse) (archive.State, *link.Outcome) {
			return step(words, now, m, "Undoing the import")
		})})
	// The server first says where the folder would go and what is in it. The folder moves once the person agreed to that.
	clean := link.Do(c, link.Act[where]{Name: "Put the folder aside", Inline: true, Done: func(where, link.Outcome) { stick(where{}); reload() },
		Call: func(ctx context.Context, conn link.Conn, p where) (link.Outcome, error) {
			dry := !link.Consented(ctx)
			done, err := migratev1connect.NewMigrateServiceClient(conn).Clean(ctx, &migratev1.CleanRequest{Source: p.source, Place: p.place, Dry: dry, Anyway: p.anyway, RequestId: rand.Text()})
			switch {
			case connect.CodeOf(err) == connect.CodeAborted:
				p.anyway = true
				stick(p)
				return link.Outcome{}, err
			case err != nil:
				return link.Outcome{}, err
			case dry:
				text := archive.Clean(p.place) + " is renamed to " + archive.Clean(done.GetTo()) + ", so " + p.title + " no longer finds it."
				if len(done.GetHeld()) > 0 {
					text += "\nIn it: " + archive.Clean(strings.Join(done.GetHeld(), ", ")) + "."
				}
				return link.Outcome{Ask: &link.Question{Title: "Put the folder of " + p.title + " aside?", Text: text, Yes: "Rename it", Danger: true}}, nil
			}
			return link.Outcome{Said: "The folder is put aside.", Detail: archive.Clean(done.GetTo())}, nil
		}})

	if planned != nil {
		return planner(plannerProps{ask: planned, source: sourceOf(sources, planned.GetSource()), close: func() { here.Come(); plan(nil); reload() }})
	}
	return ui.Page(nil, news(told(again, archive.Show(words, again)), told(undo, archive.Show(words, undo)), told(clean, ui.Outcome(clean))),
		ui.Show(sources, func(all []*migratev1.Source) element.Node {
			told, _ := standings.Value()
			return component.Col(ui.Filling(component.Props{Gap: 1}), brokenRecord(past), brokenLook(standings),
				ui.Browse(ui.Browser[origin]{Label: "Programs and imports", Items: origins(all, told, history), Page: []ui.Command{ui.Can("Look again", "r", reload)}, Key: func(o origin) string { return o.key },
					Group: func(o origin) string { return o.group }, Row: func(o origin) ui.Row { return o.row(words) },
					Detail: func(o origin) element.Node { return o.detail(words) },
					Commands: func(o origin) []ui.Command {
						switch {
						case o.imported != nil:
							if o.imported.GetState() == "undone" {
								return nil
							}
							return []ui.Command{ui.Do("Undo", "u", undo, o.imported.GetId())}
						case o.aside != nil || o.place == nil && !o.source.GetPasted():
							return nil
						}
						some := []ui.Command{ui.Can("See what would come", "e", func() {
							here.Come()
							plan(&migratev1.Ask{Source: o.source.GetName(), Place: o.place.GetPath()})
						})}
						if o.standing != nil {
							some = append(some, ui.Do("Import what changed", "g", again, o.where()))
						}
						if o.source.GetCleans() && o.place != nil {
							some = append(some, ui.Do("Put its folder aside", "f", clean, o.where()))
							if stuck.place == o.place.GetPath() && stuck.anyway {
								some = append(some, ui.Do("Put it aside anyway", "w", clean, stuck))
							}
						}
						return some
					},
					Empty: ui.Empty("Nothing to import from", "This server knows no other agent program.", ui.Can("Look again", "r", reload))}))
		}))
})

func sourceOf(sources link.Data[[]*migratev1.Source], name string) *migratev1.Source {
	all, _ := sources.Value()
	if at := slices.IndexFunc(all, func(s *migratev1.Source) bool { return s.GetName() == name }); at >= 0 {
		return all[at]
	}
	return nil
}

// brokenRecord and brokenLook say why a part of the list is missing, and nothing while it is there.
func brokenRecord(d link.Data[record]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return ui.Status(ui.Failed, "The imports of this profile cannot be followed. "+link.Sentence(d.Err()))
}

func brokenLook(d link.Data[[]*migratev1.Standing]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return ui.Status(ui.Attention, "What changed since an import is not known. "+link.Sentence(d.Err()))
}

func (o origin) row(words *lang.Language) ui.Row {
	switch {
	case o.imported != nil:
		r := ui.Row{State: ui.Good, Name: o.imported.GetTitle(), About: words.When(o.imported.GetAt().AsTime().Local()), Status: words.N(int(o.imported.GetLanded()), "one item", "%d items", int(o.imported.GetLanded()))}
		switch {
		case o.imported.GetState() == "running":
			r.State, r.Status = ui.Working, "importing"
		case o.imported.GetState() == "undone":
			r.State, r.Status = ui.Off, "undone"
		case o.imported.GetFailed() > 0:
			r.State, r.Status = ui.Attention, words.N(int(o.imported.GetFailed()), "one item failed", "%d items failed", int(o.imported.GetFailed()))
		}
		return r
	case o.aside != nil:
		return ui.Row{Name: archive.Clean(o.aside.GetFrom()), About: words.When(o.aside.GetAt().AsTime().Local()), Status: "renamed"}
	case o.place == nil:
		return ui.Row{State: ui.Off, Name: o.source.GetTitle(), About: o.source.GetAbout()}
	}
	r := ui.Row{Name: o.source.GetTitle(), About: archive.Clean(o.place.GetPath()), Status: "not imported"}
	if s := o.standing; s != nil {
		r.State, r.Status = ui.Good, "up to date"
		switch {
		case s.GetGone() != "":
			r.State, r.Status = ui.Attention, "cannot be read"
		case s.GetChanged()+s.GetFresh()+s.GetEdited() > 0:
			r.State, r.Status = ui.Attention, words.N(int(s.GetChanged()+s.GetFresh()+s.GetEdited()), "one change since", "%d changes since", int(s.GetChanged()+s.GetFresh()+s.GetEdited()))
		}
	}
	return r
}

func (o origin) detail(words *lang.Language) element.Node {
	var facts []ui.Fact
	add := func(label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	switch {
	case o.imported != nil:
		i := o.imported
		add("From", cmp.Or(archive.Clean(i.GetPlace()), "Pasted text"))
		add("When", words.When(i.GetAt().AsTime().Local()))
		add("Items", words.N(int(i.GetLanded()), "One came", "%d came", int(i.GetLanded()))+", "+words.N(int(i.GetLeft()), "one was left out", "%d were left out", int(i.GetLeft()))+", "+words.N(int(i.GetFailed()), "one failed", "%d failed", int(i.GetFailed())))
		if i.GetKeys() {
			add("Keys", "Keys and sign-ins came with it")
		}
		add("Snapshot before it", i.GetSnapshot())
		add("Files kept beside", archive.Clean(i.GetFolder()))
		if i.GetUndone() != nil {
			add("Undone", words.When(i.GetUndone().AsTime().Local()))
		}
		return ui.Sheet(facts...)
	case o.aside != nil:
		add("Was", archive.Clean(o.aside.GetFrom()))
		add("Is", archive.Clean(o.aside.GetTo()), "Rename it back by hand to use the program again.")
		return ui.Sheet(facts...)
	}
	parts := []element.Node{component.Text("Brings "+strings.TrimSuffix(o.source.GetAbout(), ".")+".", ui.Prose)}
	if o.place != nil {
		add("Folder", archive.Clean(o.place.GetPath()), o.place.GetLabel())
	}
	if s := o.standing; s != nil {
		add("Imported", words.When(s.GetLast().GetAt().AsTime().Local()))
		if s.GetGone() != "" {
			facts = append(facts, ui.Fact{Label: "Now", Value: s.GetGone(), State: ui.Attention})
		} else {
			add("Changed there", words.Number(int(s.GetChanged())))
			add("New there", words.Number(int(s.GetFresh())))
			add("Changed in both", words.Number(int(s.GetEdited())), "These stay as they are here until you choose.")
		}
	}
	if o.source.GetPrompt() != "" {
		add("Ask it for an export", o.source.GetPrompt())
	}
	if o.place == nil && !o.source.GetPasted() {
		parts = append(parts, ui.Quiet("Its files were not found on the server's computer.", ui.Prose))
	}
	var could []ui.Fact
	for _, option := range o.source.GetOptions() {
		f := ui.Fact{Label: option.GetTitle(), Value: option.GetAbout()}
		if option.GetOff() {
			f.Notes = []string{"Left out unless you ask for it."}
		}
		could = append(could, f)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, append(parts, ui.Sheet(facts...),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("What can come"), ui.Sheet(could...)))...)
}
