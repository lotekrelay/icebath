package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	connect "connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type migrateSnapshot struct {
	Rev           uint64
	Busy          string
	SourcesLoaded bool
	Sources       []*migratev1.Source
	Imports       []*migratev1.Imported
	Cleaned       []*migratev1.Aside
	Standings     []*migratev1.Standing
}

// MigratePanelProps configures the import sources and import history in Settings or Storage.
type MigratePanelProps struct {
	Runtime  *rt.Runtime
	Sources  []*migratev1.Source
	Compact  bool
	OnReload func()
	OnNotice func(string)
}

// MigratePanel lists other agents with review and import controls, and follows the import history live.
var MigratePanel = component.New(func(c *state.Ctx, p MigratePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(migrateSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	reviewing, setReviewing := state.UseState[*migratev1.Source](c, nil)
	confirm, setConfirm := state.UseState(c, kit.ConfirmDialogProps{})

	update := func(fn func(*migrateSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Migrate != nil

	loadSources := func() {
		if p.Sources != nil || svcs == nil || svcs.Migrate == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var srcs []*migratev1.Source
			if resp, err := svcs.Migrate.Sources(bg, &migratev1.SourcesRequest{}); err == nil {
				srcs = resp.GetSources()
			}
			update(func(s *migrateSnapshot) { s.SourcesLoaded = true; s.Sources = srcs })
		}()
	}
	reloadAll := func() {
		if p.OnReload != nil {
			p.OnReload()
		}
		loadSources()
	}

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		var ptr atomic.Pointer[icebath.Migrations]
		refresh := func() {
			if f := ptr.Load(); f != nil {
				update(func(s *migrateSnapshot) { s.Imports, s.Cleaned = f.Imports(), f.Cleaned() })
			}
		}
		f := cli.FollowMigrations(p.Runtime.Ctx(), &migratev1.WatchRequest{},
			func(icebath.ListChange[migratev1.Imported]) { refresh() },
			func(icebath.ListChange[migratev1.Aside]) { refresh() },
			icebath.FollowOptions{})
		ptr.Store(f)
		refresh()
		loadSources()
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))

	// Compare finished imports with their sources again whenever the history changes.
	history := ""
	for _, imp := range snap.Imports {
		history += imp.GetId() + ":" + imp.GetState() + " "
	}
	state.UseEffect(c, func() state.Cleanup {
		if !ready || history == "" || strings.Contains(history, ":running") {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			// Only a client on the server's computer may compare files; others get the plain list.
			resp, err := svcs.Migrate.Imports(bg, &migratev1.ImportsRequest{Look: true})
			if err != nil {
				resp, err = svcs.Migrate.Imports(bg, &migratev1.ImportsRequest{})
			}
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			update(func(s *migrateSnapshot) { s.Standings = resp.GetImports() })
		}()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, history))

	// stream runs Apply, Again, or Undo and reports the outcome. onRunning handles a source app that is still open.
	stream := func(busy, done string, open func(context.Context) (icebath.Stream[migratev1.ApplyResponse], error), onRunning func(why string)) {
		if !ready || storeRef.Current.Get().Busy != "" {
			return
		}
		update(func(s *migrateSnapshot) { s.Busy = busy })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Minute)
			defer cancel()
			res, failed, err := drainImport(bg, open, func(line string) {
				update(func(s *migrateSnapshot) { s.Busy = busy + " " + line })
			})
			update(func(s *migrateSnapshot) { s.Busy = "" })
			switch {
			case err != nil && onRunning != nil && connect.CodeOf(err) == connect.CodeAborted:
				onRunning(rt.DescribeError(err).Message)
				return
			case err != nil:
				notice(rt.DescribeError(err).Message)
			default:
				notice(importSummary(done, res, failed))
			}
			reloadAll()
		}()
	}
	ask := func(props kit.ConfirmDialogProps, then func()) {
		props.OnCancel = func() { setConfirm(kit.ConfirmDialogProps{}) }
		props.OnConfirm = func() {
			setConfirm(kit.ConfirmDialogProps{})
			then()
		}
		setConfirm(props)
	}

	var syncImport func(imp *migratev1.Imported, anyway bool)
	syncImport = func(imp *migratev1.Imported, anyway bool) {
		stream("Syncing...", "Synced "+imp.GetTitle(), func(bg context.Context) (icebath.Stream[migratev1.ApplyResponse], error) {
			return svcs.Migrate.Again(bg, &migratev1.AgainRequest{Source: imp.GetSource(), Place: imp.GetPlace(), Anyway: anyway})
		}, func(why string) {
			ask(kit.ConfirmDialogProps{ID: "mig-running-confirm", Title: "Sync anyway?", Message: why, ConfirmLabel: "Sync", ConfirmTone: style.Warning},
				func() { syncImport(imp, true) })
		})
	}

	// The dry run names the new folder for the confirmation; the second call renames it.
	var archive func(src *migratev1.Source, place string, imported bool, anyway bool, why string)
	archive = func(src *migratev1.Source, place string, imported bool, anyway bool, why string) {
		if !ready {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			dry, err := svcs.Migrate.Clean(bg, &migratev1.CleanRequest{Source: src.GetName(), Place: place, Dry: true})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			var details []string
			if why != "" {
				details = append(details, why)
			}
			if !imported {
				details = append(details, "This folder has not been imported yet.")
			}
			if held := dry.GetHeld(); why == "" && len(held) > 0 {
				details = append(details, "Contains "+strings.Join(held, ", ")+".")
			}
			ask(kit.ConfirmDialogProps{
				ID:           "mig-clean-confirm",
				Title:        "Archive " + src.GetTitle() + " folder?",
				Message:      "This renames " + place + " to " + dry.GetTo() + ". " + src.GetTitle() + " will no longer find it.",
				Detail:       strings.Join(details, " "),
				ConfirmLabel: "Archive",
				ConfirmTone:  style.Danger,
			}, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
					defer cancel()
					resp, err := svcs.Migrate.Clean(bg, &migratev1.CleanRequest{
						Source:    src.GetName(),
						Place:     place,
						Anyway:    anyway,
						RequestId: rand.Text(),
					})
					if err != nil && !anyway && connect.CodeOf(err) == connect.CodeAborted {
						archive(src, place, imported, true, rt.DescribeError(err).Message)
						return
					}
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice("Archived to " + resp.GetTo())
					reloadAll()
				}()
			})
		}()
	}

	sources := p.Sources
	if sources == nil {
		sources = snap.Sources
	}
	var nodes []element.Node
	if !p.Compact {
		nodes = append(nodes, kit.SectionHead(t, "Other agents", "Import credentials, sessions, and settings from compatible agents"))
	}
	if snap.Busy != "" {
		nodes = append(nodes, kit.LoadingRow(t, snap.Busy))
	}
	if len(sources) == 0 {
		if p.Compact {
			if snap.SourcesLoaded || p.Sources != nil {
				nodes = append(nodes, kit.GroupCard(t, "Import from other agents", "None detected", nil,
					component.Text("Compatible agent profiles appear here automatically when detected.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
			}
		} else {
			nodes = append(nodes, kit.EmptyState(t, "No external agent profiles detected", "Compatible installations appear here automatically.", nil))
		}
	}
	var rows []element.Node
	for _, s := range sources {
		src := s
		meta := ""
		if src.GetPasted() && len(src.GetPlaces()) == 0 {
			meta = "Paste export"
		}
		var acts []element.Node
		detected := len(src.GetPlaces()) > 0
		if places := src.GetPlaces(); len(places) > 0 {
			meta = setShortenHomePath(places[0].GetPath())
			if len(places) > 1 {
				meta = fmt.Sprintf("%s (+%d more)", setShortenHomePath(places[0].GetPath()), len(places)-1)
			}
			if src.GetCleans() {
				if len(places) == 1 {
					pl := places[0]
					acts = append(acts, kit.SecondaryBtn("mig-clean-"+src.GetName(), "Archive", style.ToneAuto, func() {
						archive(src, pl.GetPath(), pl.GetLast() != nil, false, "")
					}))
				} else {
					opts := make([]kit.SplitOption, 0, len(places))
					for i, pl := range places {
						place := pl
						label := setShortenHomePath(place.GetPath())
						if place.GetLabel() != "" {
							label = place.GetLabel() + " (" + label + ")"
						}
						opts = append(opts, kit.SplitOption{
							ID:    fmt.Sprintf("place-%d", i),
							Label: "Archive " + label,
							Run: func() {
								archive(src, place.GetPath(), place.GetLast() != nil, false, "")
							},
						})
					}
					first := places[0]
					acts = append(acts, kit.SplitButton(kit.SplitButtonProps{
						ID:        "mig-clean-" + src.GetName(),
						Label:     "Archive",
						OnDefault: func() { archive(src, first.GetPath(), first.GetLast() != nil, false, "") },
						Options:   opts,
					}))
				}
			}
		}
		if detected {
			acts = append(acts,
				kit.PrimaryBtn("mig-review-"+src.GetName(), "Import", style.Primary, func() { setReviewing(src) }),
			)
		} else {
			acts = append(acts,
				kit.SecondaryBtn("mig-review-"+src.GetName(), "Import", style.ToneAuto, func() { setReviewing(src) }),
			)
		}
		rows = append(rows, kit.ListRow(t, src.GetTitle(), meta, src.GetAbout(), acts...))
	}
	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}

	drift := map[string]*migratev1.Standing{}
	for _, st := range snap.Standings {
		drift[st.GetLast().GetId()] = st
	}
	var importRows []element.Node
	for i := len(snap.Imports) - 1; i >= 0; i-- {
		imp := snap.Imports[i]
		dot := t.Success
		var meta []string
		if imp.GetAt() != nil {
			meta = append(meta, imp.GetAt().AsTime().Local().Format("Jan 2 15:04"))
		}
		counts := []string{fmt.Sprintf("%d imported", imp.GetLanded())}
		if imp.GetLeft() > 0 {
			counts = append(counts, fmt.Sprintf("%d skipped", imp.GetLeft()))
		}
		if imp.GetFailed() > 0 {
			dot = t.Warning
			counts = append(counts, fmt.Sprintf("%d failed", imp.GetFailed()))
		}
		meta = append(meta, strings.Join(counts, ", "))
		var descParts []string
		if imp.GetPlace() != "" {
			descParts = append(descParts, setShortenHomePath(imp.GetPlace()))
		}
		if imp.GetSnapshot() != "" {
			descParts = append(descParts, "Snapshot saved")
		}
		if imp.GetFolder() != "" {
			descParts = append(descParts, "Files in "+setShortenHomePath(imp.GetFolder()))
		}
		var acts []element.Node
		switch imp.GetState() {
		case "running":
			dot = t.Primary
			meta = append(meta, "Running")
		case "undone":
			dot = t.FGDisabled
			meta = append(meta, "Undone")
		default:
			if st := drift[imp.GetId()]; st != nil {
				var changes []string
				if n := st.GetChanged(); n > 0 {
					changes = append(changes, fmt.Sprintf("%d changed", n))
				}
				if n := st.GetFresh(); n > 0 {
					changes = append(changes, fmt.Sprintf("%d new", n))
				}
				if n := st.GetEdited(); n > 0 {
					changes = append(changes, fmt.Sprintf("%d changed on both sides", n))
				}
				if len(changes) > 0 {
					meta = append(meta, strings.Join(changes, ", "))
				}
				if st.GetGone() != "" {
					descParts = append([]string{st.GetGone()}, descParts...)
				} else if imp.GetPlace() != "" {
					acts = append(acts, kit.SecondaryBtn("mig-sync-"+imp.GetId(), "Sync", style.ToneAuto, func() { syncImport(imp, false) }))
				}
			}
			acts = append(acts, kit.SecondaryBtn("mig-undo-"+imp.GetId(), "Undo", style.Danger, func() {
				ask(kit.ConfirmDialogProps{
					ID:           "mig-undo-confirm",
					Title:        "Undo import from " + imp.GetTitle() + "?",
					Message:      "Removes imported items and restores overwritten ones. Any items you edited afterward are kept.",
					ConfirmLabel: "Undo import",
					ConfirmTone:  style.Danger,
				}, func() {
					stream("Undoing import...", "Import undone", func(bg context.Context) (icebath.Stream[migratev1.ApplyResponse], error) {
						return svcs.Migrate.Undo(bg, &migratev1.UndoRequest{Id: imp.GetId()})
					}, nil)
				})
			}))
		}
		importRows = append(importRows, kit.DotListRow(t, dot, imp.GetTitle(), strings.Join(meta, " · "), strings.Join(descParts, " · "), acts...))
	}
	if card := kit.GroupCard(t, "Import history", "", nil, importRows...); card != nil {
		nodes = append(nodes, card)
	}

	var cleanedRows []element.Node
	for _, a := range snap.Cleaned {
		when := ""
		if a.GetAt() != nil {
			when = a.GetAt().AsTime().Local().Format("Jan 2 15:04")
		}
		cleanedRows = append(cleanedRows, kit.ListRow(t, setShortenHomePath(a.GetFrom()), when, "Moved to "+setShortenHomePath(a.GetTo())))
	}
	if card := kit.GroupCard(t, "Archived folders", "", nil, cleanedRows...); card != nil {
		nodes = append(nodes, card)
	}

	// Keyed so a new history card above it does not reset the review.
	if reviewing != nil {
		nodes = append(nodes, MigratePlanDialog(MigratePlanDialogProps{
			Runtime:  p.Runtime,
			Source:   reviewing,
			OnClose:  func() { setReviewing(nil) },
			OnReload: reloadAll,
		}).Key("mig-plan"))
	}
	if confirm.ID != "" {
		nodes = append(nodes, kit.ConfirmDialog(t, confirm))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// setShortenHomePath collapses the user's home directory prefix to ~/ for compact path display.
func setShortenHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	home = filepath.Clean(home)
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// drainImport reads an import stream to its end and returns the final result and the messages of failed items.
func drainImport(bg context.Context, open func(context.Context) (icebath.Stream[migratev1.ApplyResponse], error), onLine func(string)) (*migratev1.Result, []string, error) {
	stream, err := open(bg)
	if err != nil {
		return nil, nil, err
	}
	defer stream.Close()
	var res *migratev1.Result
	var failed []string
	for {
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return res, failed, nil
		}
		if err != nil {
			return res, failed, err
		}
		if msg.GetLine() != "" {
			onLine(msg.GetLine())
		}
		if out := msg.GetOutcome(); out != nil {
			onLine(out.GetTitle())
			if out.GetFailed() {
				failed = append(failed, out.GetTitle()+": "+out.GetSaid())
			}
		}
		if msg.GetResult() != nil {
			res = msg.GetResult()
		}
	}
}

func importSummary(done string, res *migratev1.Result, failed []string) string {
	msg := fmt.Sprintf("%s · %d done", done, res.GetDone())
	if len(failed) > 0 {
		msg += fmt.Sprintf(" · %d failed. %s", len(failed), failed[0])
	}
	return msg
}
