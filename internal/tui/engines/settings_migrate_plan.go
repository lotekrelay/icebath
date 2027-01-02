package engines

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	connect "connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type migratePlanState struct {
	Rev      uint64
	Busy     string
	Err      string
	Said     string
	Ask      *migratev1.Ask
	Plan     *migratev1.PlanResponse
	Finished bool
	Result   *migratev1.Result
	Failed   []string
}

// MigratePlanDialogProps configures the import review dialog for one source.
type MigratePlanDialogProps struct {
	Runtime  *rt.Runtime
	Source   *migratev1.Source
	OnClose  func()
	OnReload func()
}

// MigratePlanDialog previews an import item by item, edits the selection, and imports it.
var MigratePlanDialog = component.New(func(c *state.Ctx, p MigratePlanDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	place := ""
	if places := p.Source.GetPlaces(); len(places) > 0 {
		place = places[0].GetPath()
	}
	storeRef := state.UseRef(c, state.NewStore(migratePlanState{Ask: &migratev1.Ask{Source: p.Source.GetName(), Place: place}}))
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	needsPaste := place == "" && p.Source.GetPasted()
	initTab := "items"
	if needsPaste {
		initTab = "options"
	}
	tab, setTab := state.UseState(c, initTab)
	folder, setFolder := state.UseState(c, place)
	pasted, setPasted := state.UseState(c, "")
	into, setInto := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	confirmRunning, setConfirmRunning := state.UseState(c, "")
	confirmRisk, setConfirmRisk := state.UseState(c, "")

	update := func(fn func(*migratePlanState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	svcs := p.Runtime.Services()

	// start marks the dialog busy and runs fn until it ends or the dialog closes.
	start := func(busy string, fn func(context.Context) error) {
		if storeRef.Current.Get().Busy != "" {
			return
		}
		if svcs == nil || svcs.Migrate == nil {
			update(func(s *migratePlanState) { s.Err = "Disconnected from server" })
			return
		}
		update(func(s *migratePlanState) { s.Busy = busy; s.Err = ""; s.Said = "" })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			err := fn(bg)
			update(func(s *migratePlanState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}
	// withEdits returns a cloned Ask with the current typed inputs merged so toggling options never drops edits.
	withEdits := func(base *migratev1.Ask) *migratev1.Ask {
		var next *migratev1.Ask
		if base != nil {
			next = proto.CloneOf(base)
		} else {
			next = &migratev1.Ask{Source: p.Source.GetName()}
		}
		next.Place = strings.TrimSpace(folder)
		next.Text = pasted
		next.Into = strings.TrimSpace(into)
		vals := map[string]string{}
		for k, v := range values {
			if strings.TrimSpace(v) != "" {
				vals[k] = strings.TrimSpace(v)
			}
		}
		next.Values = vals
		return next
	}
	plan := func(ask *migratev1.Ask) {
		cloned := proto.CloneOf(ask)
		start("Reading "+p.Source.GetTitle()+"...", func(bg context.Context) error {
			resp, err := svcs.Migrate.Plan(bg, &migratev1.PlanRequest{Ask: cloned})
			update(func(s *migratePlanState) { s.Ask, s.Plan = cloned, resp })
			return err
		})
	}
	edit := func(req *migratev1.EditRequest) {
		req.Ask = withEdits(storeRef.Current.Get().Ask)
		start("Updating plan...", func(bg context.Context) error {
			resp, err := svcs.Migrate.Edit(bg, req)
			if err != nil {
				return err
			}
			update(func(s *migratePlanState) { s.Ask, s.Plan, s.Said = resp.GetAsk(), resp.GetPlan(), resp.GetSaid() })
			return nil
		})
	}
	// change plans again with one part of the request replaced. Item choices belong to the old plan and are dropped.
	change := func(fn func(*migratev1.Ask)) {
		next := withEdits(storeRef.Current.Get().Ask)
		next.Choices = nil
		next.Anyway = false
		fn(next)
		plan(next)
	}
	apply := func(anyway bool) {
		setConfirmRunning("")
		setConfirmRisk("")
		cur := storeRef.Current.Get()
		ask := proto.CloneOf(cur.Ask)
		if ask == nil {
			ask = &migratev1.Ask{Source: p.Source.GetName()}
		}
		ask.Anyway = anyway
		digest := cur.Plan.GetDigest()
		start("Importing...", func(bg context.Context) error {
			res, failed, err := drainImport(bg, func(bg context.Context) (icebath.Stream[migratev1.ApplyResponse], error) {
				return svcs.Migrate.Apply(bg, &migratev1.ApplyRequest{Ask: ask, Digest: digest})
			}, func(line string) {
				update(func(s *migratePlanState) { s.Busy = "Importing... " + line })
			})
			if !anyway && connect.CodeOf(err) == connect.CodeAborted {
				setConfirmRunning(rt.DescribeError(err).Message)
				return nil
			}
			if p.OnReload != nil {
				p.OnReload()
			}
			if err == nil {
				update(func(s *migratePlanState) { s.Finished, s.Result, s.Failed = true, res, failed })
			}
			return err
		})
	}
	requestApply := func() {
		var warnings []string
		secretCount := 0
		for _, it := range snap.Plan.GetItems() {
			if !it.GetComes() {
				continue
			}
			if it.GetAsk() != "" {
				warnings = append(warnings, it.GetTitle()+": "+it.GetAsk())
			}
			if it.GetSecret() {
				secretCount++
			}
		}
		if len(warnings) > 0 || secretCount > 0 || snap.Ask.GetKeys() {
			var lines []string
			if secretCount > 0 {
				lines = append(lines, fmt.Sprintf("Includes %s (API keys, tokens, or passwords).", kit.Plural(secretCount, "secret", "secrets")))
			} else if snap.Ask.GetKeys() {
				lines = append(lines, "Includes API keys, tokens, and passwords.")
			}
			lines = append(lines, warnings...)
			setConfirmRisk(strings.Join(lines, "\n"))
			return
		}
		apply(false)
	}

	state.UseEffect(c, func() state.Cleanup {
		if !needsPaste {
			plan(snap.Ask)
		}
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.On(p.Runtime, p.Source.GetName()))

	coming := 0
	for _, it := range snap.Plan.GetItems() {
		if it.GetComes() {
			coming++
		}
	}
	busy := snap.Busy != ""

	field := func(id, label, placeholder, val string, set func(string)) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(val, set),
					},
					Placeholder: placeholder,
				},
			}),
		)
	}
	areaField := func(id, label, placeholder, val string, set func(string)) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:          id,
				Value:       state.Bind(val, set),
				Placeholder: placeholder,
				MinRows:     1,
				MaxRows:     4,
				InModal:     true,
			}),
		)
	}
	toggle := func(id string, on bool, fn func(bool)) element.Node {
		return component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: busy},
				Value: state.Bind(on, fn),
			},
		})
	}
	picker := func(id string, width int, val string, opts []component.Choice[string], fn func(string)) element.Node {
		w := style.Full
		if width > 0 {
			w = style.Cells(width)
		}
		return component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: w, Elevation: style.Flat, Disabled: busy},
				Value: state.Bind(val, fn),
			},
			Choices: component.Choices[string]{Options: opts},
		})
	}
	settleChoices := func(vals ...string) []component.Choice[string] {
		var out []component.Choice[string]
		for _, v := range vals {
			if v == "" {
				continue
			}
			out = append(out, component.Choice[string]{Item: component.Item{Label: strings.ToUpper(v[:1]) + v[1:]}, Value: v})
		}
		return out
	}

	var subHeader element.Node
	if !snap.Finished {
		subHeader = kit.SegmentedBar("mig-tab", []kit.SegmentOption{
			{Label: "Items", Value: "items"},
			{Label: "Options", Value: "options"},
		}, tab, setTab)
	}
	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, snap.Busy))
	} else if snap.Said != "" {
		body = append(body, component.Text(snap.Said, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}

	switch {
	case snap.Finished:
		body = append(body, kit.StatusRow(t.Success, t.Success, fmt.Sprintf("%d imported into %s", snap.Result.GetDone(), snap.Result.GetProfile())))
		if snap.Result.GetSnapshot() != "" {
			body = append(body, kit.StatusRow(t.FGSecondary, t.FGSecondary, "Previous settings saved in snapshot "+snap.Result.GetSnapshot()))
		}
		if snap.Result.GetFolder() != "" {
			body = append(body, kit.StatusRow(t.FGSecondary, t.FGSecondary, "Auxiliary files saved in "+snap.Result.GetFolder()))
		}
		for _, f := range snap.Failed {
			body = append(body, kit.StatusRow(t.Danger, t.FG, f))
		}

	case tab == "options":
		if places := p.Source.GetPlaces(); len(places) > 1 {
			var opts []component.Choice[string]
			for _, pl := range places {
				lbl := pl.GetPath()
				if pl.GetLabel() != "" {
					lbl = pl.GetLabel() + " · " + pl.GetPath()
				}
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: pl.GetPath()})
			}
			body = append(body, picker("mig-place", 0, folder, opts, func(v string) {
				setFolder(v)
				change(func(a *migratev1.Ask) { a.Place = v })
			}))
		}
		body = append(body, field("mig-folder", "Folder", "Path on the server", folder, setFolder))
		if p.Source.GetPasted() {
			if prompt := p.Source.GetPrompt(); prompt != "" {
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					component.Text("Send this prompt to "+p.Source.GetTitle()+" and paste its reply below", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					component.Text(prompt, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				))
			}
			body = append(body, component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "mig-paste", Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(pasted, setPasted),
					},
					Placeholder: "Paste export...",
				},
				Rows:           4,
				MaxRows:        8,
				ExternalEditor: true,
			}))
		}
		for _, f := range p.Source.GetFields() {
			name := f.GetName()
			body = append(body, areaField("mig-field-"+name, f.GetTitle(), strings.TrimSuffix(f.GetAbout(), "."), values[name], func(v string) {
				next := map[string]string{name: v}
				for k, old := range values {
					if k != name {
						next[k] = old
					}
				}
				setValues(next)
			}))
		}
		body = append(body,
			field("mig-into", "Import into a new profile (optional)", "New profile name", into, setInto),
			component.Row(component.Props{Width: style.Full, JustifyContent: style.End, FlexShrink: style.Off},
				kit.SecondaryBtn("mig-replan", "Update plan", style.ToneAuto, func() {
					change(func(a *migratev1.Ask) {
						a.Place, a.Text, a.Into, a.Values = strings.TrimSpace(folder), pasted, strings.TrimSpace(into), map[string]string{}
						for k, v := range values {
							if strings.TrimSpace(v) != "" {
								a.Values[k] = strings.TrimSpace(v)
							}
						}
					})
				}),
			),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Include keys", "", "Import API keys, tokens, and passwords",
				toggle("mig-keys", snap.Ask.GetKeys(), func(on bool) { change(func(a *migratev1.Ask) { a.Keys = on }) }), false),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Conflicts", "", "Default for items this profile already has",
				picker("mig-settle", 18, cmp.Or(snap.Ask.GetSettle(), "keep"), settleChoices("keep", "replace", "rename"), func(v string) {
					change(func(a *migratev1.Ask) { a.Settle = v })
				}), false),
		)
		var preset *migratev1.Preset
		if presets := p.Source.GetPresets(); len(presets) > 0 {
			opts := []component.Choice[string]{{Item: component.Item{Label: "Default"}, Value: ""}}
			for _, pr := range presets {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: pr.GetTitle()}, Value: pr.GetName()})
				if pr.GetName() == snap.Ask.GetPreset() {
					preset = pr
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Preset", "", "",
				picker("mig-preset", 26, snap.Ask.GetPreset(), opts, func(v string) {
					change(func(a *migratev1.Ask) { a.Preset, a.With, a.Without = v, nil, nil })
				}), false))
		}
		for _, o := range p.Source.GetOptions() {
			id := o.GetId()
			on := !o.GetOff()
			if preset != nil {
				on = slices.Contains(preset.GetOptions(), id)
			}
			on = (on || slices.Contains(snap.Ask.GetWith(), id)) && !slices.Contains(snap.Ask.GetWithout(), id)
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, o.GetTitle(), "", o.GetAbout(),
				toggle("mig-opt-"+id, on, func(bool) {
					edit(&migratev1.EditRequest{Kind: migratev1.EditKind_EDIT_KIND_PART, Option: id})
				}), false))
		}

	case snap.Plan != nil:
		if running := snap.Plan.GetRunning(); len(running) > 0 {
			body = append(body, kit.StatusRow(t.Warning, t.FG, p.Source.GetTitle()+" is running: "+strings.Join(running, ", ")))
		}
		for _, n := range snap.Plan.GetNotes() {
			body = append(body, kit.StatusRow(t.FGSecondary, t.FGSecondary, n))
		}
		if len(snap.Plan.GetItems()) == 0 {
			body = append(body, component.Text("Nothing to import", style.Style{FG: t.FGSecondary}))
		}
		for _, k := range snap.Plan.GetKinds() {
			var kindItems []*migratev1.Item
			for _, it := range snap.Plan.GetItems() {
				if it.GetKind() == k.GetId() {
					kindItems = append(kindItems, it)
				}
			}
			if len(kindItems) == 0 {
				continue
			}
			if len(body) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			skipHeading := len(kindItems) == 1 && strings.EqualFold(strings.TrimSpace(kindItems[0].GetTitle()), strings.TrimSpace(k.GetTitle()))
			if !skipHeading {
				body = append(body, component.Text(k.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
			}
			for _, it := range kindItems {
				item := it
				desc := cmp.Or(item.GetAsk(), item.GetShown(), item.GetDoes())
				var meta []string
				if part := item.GetPart(); part != "" && !strings.EqualFold(part, k.GetId()) && !strings.EqualFold(part, k.GetTitle()) {
					meta = append(meta, part)
				}
				switch item.GetState() {
				case migratev1.State_STATE_SAME:
					meta = append(meta, "already in profile")
				case migratev1.State_STATE_DIFFERS:
					meta = append(meta, "conflict")
					if item.GetHeld() != "" {
						desc += " · Current: " + item.GetHeld()
					}
				case migratev1.State_STATE_REFUSED:
					meta = append(meta, "unavailable")
					desc = item.GetWhy()
				}
				switch item.GetAgain() {
				case migratev1.Again_AGAIN_CHANGED:
					meta = append(meta, "changed at source")
				case migratev1.Again_AGAIN_EDITED:
					meta = append(meta, "changed on both sides")
				case migratev1.Again_AGAIN_DROPPED:
					meta = append(meta, "skipped before")
				}
				if item.GetSecret() {
					meta = append(meta, "secret")
				}
				if item.GetFrom() != "" && item.GetTo() != "" && !strings.Contains(desc, item.GetTo()) {
					desc = strings.TrimSpace(desc + " (" + item.GetFrom() + " → " + item.GetTo() + ")")
				} else if item.GetTo() != "" && !strings.Contains(desc, item.GetTo()) {
					desc = strings.TrimSpace(desc + " → " + item.GetTo())
				}
				if note := item.GetNote(); note != "" {
					desc = strings.TrimSpace(desc + " " + note)
				}
				var right []element.Node
				if item.GetState() != migratev1.State_STATE_REFUSED {
					if len(item.GetSettles()) > 0 {
						right = append(right, picker("mig-settle-"+item.GetKey(), 18, cmp.Or(item.GetSettle(), "keep"),
							settleChoices(append([]string{"keep"}, item.GetSettles()...)...), func(v string) {
								edit(&migratev1.EditRequest{Kind: migratev1.EditKind_EDIT_KIND_SETTLE, Key: item.GetKey(), Settle: v})
							}))
					}
					if item.GetState() != migratev1.State_STATE_SAME || item.GetComes() {
						right = append(right, toggle("mig-take-"+item.GetKey(), item.GetComes(), func(bool) {
							edit(&migratev1.EditRequest{Kind: migratev1.EditKind_EDIT_KIND_TAKE, Key: item.GetKey()})
						}))
					}
				}
				body = append(body, kit.ListRow(t, item.GetTitle(), strings.Join(meta, " · "), desc, right...))
			}
		}
		if left := snap.Plan.GetLeft(); len(left) > 0 {
			body = append(body, kit.Hairline(t, 1), component.Text("Not supported", style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
			for _, l := range left {
				body = append(body, kit.StatusRow(t.FGDisabled, t.FGSecondary, l))
			}
		}
	}

	sub := ""
	if snap.Plan != nil {
		srcPath := strings.TrimSpace(snap.Plan.GetPlace().GetPath())
		dstProf := strings.TrimSpace(snap.Plan.GetProfile())
		switch {
		case srcPath != "" && dstProf != "":
			sub = srcPath + " → " + dstProf
		case dstProf != "":
			sub = "Into " + dstProf
		default:
			sub = srcPath
		}
	}
	actions := []element.Node{kit.SecondaryBtn("mig-plan-done", "Close", style.ToneAuto, p.OnClose)}
	if coming > 0 && !snap.Finished && !busy {
		actions = append(actions, kit.PrimaryBtn("mig-plan-apply", fmt.Sprintf("Import (%d)", coming), style.Primary, requestApply))
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "mig-plan-dialog",
		Title:     "Import from " + p.Source.GetTitle(),
		Subtitle:  sub,
		SubHeader: subHeader,
		MinWidth:  60,
		MaxWidth:  88,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))}
	if confirmRisk != "" {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mig-plan-risk-confirm",
			Title:        "Confirm import?",
			Message:      confirmRisk,
			ConfirmLabel: "Import",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmRisk("") },
			OnConfirm:    func() { apply(false) },
		}))
	}
	if confirmRunning != "" {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mig-plan-running",
			Title:        "Import anyway?",
			Message:      confirmRunning,
			ConfirmLabel: "Import",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmRunning("") },
			OnConfirm:    func() { apply(true) },
		}))
	}
	return element.Fragment(nodes...)
})
