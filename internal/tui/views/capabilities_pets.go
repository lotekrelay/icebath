package views

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/fsx"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const petIndexPage = 40

type petsData struct {
	Rev       uint64
	Loaded    bool
	Err       string
	Busy      string
	List      *petv1.ListResponse
	Hatches   []*petv1.Hatching
	Refetched *petv1.RefetchResponse
	Index     *petv1.IndexResponse
	IndexBusy bool
	IndexErr  string
	Quote     *petv1.QuoteResponse
	QuoteErr  string
}

// PetsPanelProps configures the pets card inside Extensions.
type PetsPanelProps struct {
	Runtime    *rt.Runtime
	Pets       *petv1.ListResponse
	OnOpen     func(tab string)
	OnNavigate func(nav.Route)
	OnChanged  func()
	OnNotice   func(string)
}

// PetsPanel lists installed pets and opens the pets dialog.
var PetsPanel = component.New(func(c *state.Ctx, p PetsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	open, setOpen := state.UseState(c, false)

	openPets := func() {
		if p.OnOpen != nil {
			p.OnOpen("installed")
			return
		}
		setOpen(true)
	}
	var actions []element.Node
	if p.OnNavigate != nil {
		actions = append(actions, kit.SecondaryBtn("pets-settings", "Settings", style.ToneAuto, func() {
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "widgets.pet", Target: "widgets.pet"})
		}))
	}
	actions = append(actions, kit.SecondaryBtn("pets-manage", "Manage", style.ToneAuto, openPets))
	actionRow := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, actions...)

	var card element.Node
	if len(p.Pets.GetPets()) == 0 {
		card = kit.GroupCard(t, "", "", nil, kit.ListRow(t, "Pets", "", "No pets installed", actions...))
	} else {
		var petRows []element.Node
		for _, pt := range p.Pets.GetPets() {
			petRows = append(petRows, kit.ListRow(t, petTitle(pt), petMeta(pt), pt.GetDescription()))
		}
		card = kit.GroupCard(t, "Pets", fmt.Sprintf("%d installed", len(petRows)), actionRow, petRows...)
	}
	var dlg element.Node
	if p.OnOpen == nil && open {
		dlg = petsDialog(petsDialogProps{
			Runtime:    p.Runtime,
			OnClose:    func() { setOpen(false) },
			OnNavigate: p.OnNavigate,
			OnChanged:  p.OnChanged,
			OnNotice:   p.OnNotice,
		})
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, card, dlg)
})

func petTitle(pt *petv1.Pet) string {
	if pt.GetTitle() != "" {
		return pt.GetTitle()
	}
	return pt.GetName()
}

func petMeta(pt *petv1.Pet) string {
	if pt.GetHatched() {
		return pt.GetName() + " · custom"
	}
	return pt.GetName()
}

// petInput renders a labeled text input for the pet dialogs.
func petInput(t style.Theme, id, label, placeholder, value string, focus, disabled bool, onChange func(string), onSubmit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        id,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: focus,
						Disabled:  disabled,
					},
					Value: state.Bind(value, onChange),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { onSubmit() },
			},
		}),
	)
}

func petErrPanel(t style.Theme, msg string) element.Node {
	return kit.TintPanel(t, style.Danger, 2, 0,
		component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
	)
}

type petsDialogProps struct {
	Runtime    *rt.Runtime
	InitialTab string
	InitialPet string
	OnNavigate func(nav.Route)
	OnClose    func()
	OnChanged  func()
	OnNotice   func(string)
}

// petsDialog holds the installed pets, the index, and hatching.
var petsDialog = component.New(func(c *state.Ctx, p petsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(petsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	indexCancelRef := state.UseRef[context.CancelFunc](c, nil)
	indexGenRef := state.UseRef(c, &atomic.Uint64{})
	data := state.Use(c, storeRef.Current)

	initTab := p.InitialTab
	if initTab != "index" && initTab != "hatch" {
		initTab = "installed"
	}
	tab, setTab := state.UseState(c, initTab)
	source, setSource := state.UseState(c, "")
	query, setQuery := state.UseState(c, "")
	shown, setShown := state.UseState(c, petIndexPage)
	openPetID, setOpenPetID := state.UseState(c, p.InitialPet)
	openHatch, setOpenHatch := state.UseState(c, "")
	form, setForm := state.UseState(c, petHatchForm{})
	debounced := state.UseDebounce(c, strings.TrimSpace(query), 200*time.Millisecond)

	state.UseEffect(c, func() state.Cleanup {
		if p.InitialTab == "installed" || p.InitialTab == "index" || p.InitialTab == "hatch" {
			setTab(p.InitialTab)
		}
		return nil
	}, state.On(p.InitialTab))

	state.UseEffect(c, func() state.Cleanup {
		if p.InitialPet != "" {
			setOpenPetID(p.InitialPet)
		}
		return nil
	}, state.On(p.InitialPet))

	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if cancel := indexCancelRef.Current; cancel != nil {
				cancel()
				indexCancelRef.Current = nil
			}
		}
	}, state.OnMount)

	updateData := func(fn func(*petsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}

	svcs := p.Runtime.Services()

	reload := func() {
		if svcs == nil || svcs.Pet == nil {
			updateData(func(d *petsData) { d.Loaded, d.Err = true, "Disconnected from server" })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			list, err := svcs.Pet.List(bg, &petv1.ListRequest{})
			hatches, herr := svcs.Pet.Hatches(bg, &petv1.HatchesRequest{})
			updateData(func(d *petsData) {
				d.Loaded = true
				d.Err = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.List = list
				}
				if herr != nil {
					d.Err = rt.DescribeError(herr).Message
				} else {
					d.Hatches = hatches.GetHatches()
				}
			})
		}()
	}

	loadIndex := func(q string, fresh bool) {
		if svcs == nil || svcs.Pet == nil {
			return
		}
		if prev := indexCancelRef.Current; prev != nil {
			prev()
		}
		gen := indexGenRef.Current.Add(1)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
		indexCancelRef.Current = cancel
		updateData(func(d *petsData) { d.IndexBusy, d.IndexErr = true, "" })
		go func() {
			defer cancel()
			resp, err := svcs.Pet.Index(bg, &petv1.IndexRequest{Query: q, Fresh: fresh})
			if bg.Err() == context.Canceled || indexGenRef.Current.Load() != gen {
				return
			}
			updateData(func(d *petsData) {
				d.IndexBusy = false
				if err != nil {
					d.IndexErr = rt.DescribeError(err).Message
					return
				}
				d.Index = resp
			})
		}()
	}

	changed := func() {
		if p.OnChanged != nil {
			p.OnChanged()
		}
	}

	// Reloads when the server reports a pet or hatch change.
	state.UseEffect(c, func() state.Cleanup {
		reload()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		f := cli.FollowChanges(p.Runtime.Ctx(), &agentv1.ChangesRequest{Topics: []string{"pet", "hatches"}}, func(ch *agentv1.Change) {
			if ch.GetTopic() == "" {
				return
			}
			reload()
			if ch.GetTopic() == "pet" {
				changed()
			}
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		if tab == "index" {
			setShown(petIndexPage)
			loadIndex(debounced, false)
		}
		return nil
	}, state.On(tab, debounced))

	state.UseEffect(c, func() state.Cleanup {
		if tab != "hatch" || svcs == nil || svcs.Pet == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Pet.Quote(bg, &petv1.QuoteRequest{Looks: int32(form.Looks), Looking: form.looking()})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *petsData) {
				d.Quote, d.QuoteErr = resp, ""
				if err != nil {
					d.QuoteErr = rt.DescribeError(err).Message
				}
			})
		}()
		return cancel
	}, state.On(tab, form.Looks, form.Looking, shellSnap.Profile))

	install := func(key string, call func(context.Context) (*petv1.PetResponse, error), done func()) {
		if data.Busy != "" {
			return
		}
		updateData(func(d *petsData) { d.Busy, d.Err = key, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
			defer cancel()
			resp, err := call(bg)
			updateData(func(d *petsData) {
				d.Busy = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
			if err != nil {
				return
			}
			notice("Installed " + petTitle(resp.GetPet()))
			if done != nil {
				done()
			}
		}()
	}

	var body []element.Node
	var headActs []element.Node

	switch tab {
	case "index":
		headActs = append(headActs, kit.SecondaryBtn("pets-index-refresh", "Refresh", style.ToneAuto, func() { loadIndex(debounced, true) }))
		body = append(body, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "pets-index-search",
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: true,
					},
					Value: state.Bind(query, setQuery),
				},
				Placeholder: "Search pets...",
			},
			Prefix: "⌕ ",
		}))
		if data.Err != "" {
			body = append(body, petErrPanel(t, data.Err))
		}
		entries := data.Index.GetEntries()
		switch {
		case data.IndexErr != "":
			body = append(body, petErrPanel(t, data.IndexErr))
		case data.Index == nil:
			body = append(body, kit.LoadingRow(t, "Loading pet index..."))
		case len(entries) == 0:
			body = append(body, component.Text("No matching pets", style.Style{FG: t.FGSecondary}))
		default:
			var rows []element.Node
			for i, e := range entries {
				if i >= shown {
					break
				}
				ent := e
				title := ent.GetTitle()
				if title == "" {
					title = ent.GetName()
				}
				meta := ent.GetKind()
				if ent.GetCurated() {
					meta += " · curated"
				}
				if ent.GetInstalled() {
					meta += " · installed"
				}
				desc := ""
				if ent.GetBy() != "" {
					desc = "by " + ent.GetBy()
				}
				lbl, tone := "Install", style.Primary
				if ent.GetInstalled() {
					lbl, tone = "Reinstall", style.ToneAuto
				}
				if data.Busy == "entry:"+ent.GetName() {
					lbl = "Installing..."
				}
				if i > 0 {
					rows = append(rows, kit.Hairline(t, 1))
				}
				rows = append(rows, kit.ListRow(t, title, meta, desc,
					kit.SecondaryBtn("pets-get-"+ent.GetName(), lbl, tone, func() {
						if svcs == nil || svcs.Pet == nil {
							return
						}
						install("entry:"+ent.GetName(), func(bg context.Context) (*petv1.PetResponse, error) {
							return svcs.Pet.Install(bg, &petv1.InstallRequest{Entry: ent.GetName(), Force: ent.GetInstalled()})
						}, func() { loadIndex(debounced, false) })
					}),
				))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...))
			if len(entries) > shown {
				body = append(body, kit.SecondaryBtn("pets-index-more", fmt.Sprintf("Show more (%d)", len(entries)-shown), style.ToneAuto, func() {
					setShown(shown + petIndexPage)
				}))
			}
		}

	case "hatch":
		body = append(body, renderPetHatchTab(t, p, data, form, setForm, updateData, setOpenHatch, notice)...)

	default:
		if svcs != nil && svcs.Pet != nil {
			lbl := "Redownload missing"
			if data.Busy == "refetch" {
				lbl = "Downloading..."
			}
			headActs = append(headActs, kit.SecondaryBtn("pets-refetch", lbl, style.ToneAuto, func() {
				if data.Busy != "" {
					return
				}
				updateData(func(d *petsData) { d.Busy, d.Err, d.Refetched = "refetch", "", nil })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
					defer cancel()
					resp, err := svcs.Pet.Refetch(bg, &petv1.RefetchRequest{})
					updateData(func(d *petsData) {
						d.Busy = ""
						d.Refetched = resp
						if err != nil {
							d.Err = rt.DescribeError(err).Message
						}
					})
				}()
			}))
		}
		installSource := func() {
			cli := p.Runtime.Client()
			from := strings.TrimSpace(source)
			if cli == nil || from == "" {
				return
			}
			install("source", func(bg context.Context) (*petv1.PetResponse, error) {
				return cli.InstallPet(bg, "", from, p.Runtime.CWD())
			}, func() { setSource("") })
		}
		addLbl := "Install"
		if data.Busy == "source" {
			addLbl = "Installing..."
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "pets-source",
							FlexGrow:  1,
							FlexBasis: style.Zero,
							MinWidth:  style.Zero,
							Material:  style.Panel,
							Elevation: style.Flat,
						},
						Value: state.Bind(source, setSource),
					},
					Placeholder: "URL or path to a pet .zip or sprite sheet...",
					OnSubmit:    func(string) { installSource() },
				},
			}),
			kit.PrimaryBtn("pets-source-add", addLbl, style.Primary, installSource),
		))
		if data.Err != "" {
			body = append(body, petErrPanel(t, data.Err))
		}
		if rf := data.Refetched; rf != nil {
			if len(rf.GetFetched()) > 0 {
				body = append(body, kit.StatusRow(t.Success, t.FG, "Downloaded "+strings.Join(rf.GetFetched(), ", ")))
			}
			for _, f := range rf.GetFailed() {
				body = append(body, kit.StatusRow(t.Danger, t.FG, f.GetName()+": "+f.GetWhy()))
			}
			if len(rf.GetFetched()) == 0 && len(rf.GetFailed()) == 0 {
				body = append(body, kit.StatusRow(t.Success, t.FG, "No pet files missing"))
			}
		}
		if !data.Loaded {
			body = append(body, kit.LoadingRow(t, "Loading pets..."))
			break
		}
		var rows []element.Node
		for _, pt := range data.List.GetPets() {
			pet := pt
			if len(rows) > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			rows = append(rows, kit.ListRow(t, petTitle(pet), petMeta(pet), pet.GetDescription(),
				kit.SecondaryBtn("pet-open-"+pet.GetName(), "Details", style.ToneAuto, func() { setOpenPetID(pet.GetName()) }),
			))
		}
		folder := data.List.GetFolder()
		for _, b := range data.List.GetBroken() {
			if len(rows) > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			brokenDesc := b.GetWhy()
			if folder != "" {
				brokenPath := filepath.Join(folder, b.GetName())
				if brokenDesc != "" {
					brokenDesc = brokenDesc + " · " + brokenPath
				} else {
					brokenDesc = brokenPath
				}
			}
			rows = append(rows, kit.DotListRow(t, t.Danger, b.GetName(), "broken", brokenDesc))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No pets installed", "Install one from the index or hatch your own.", nil))
		} else {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...))
		}
	}

	if p.OnNavigate != nil {
		headActs = append(headActs, kit.SecondaryBtn("pets-dialog-settings", "Settings", style.ToneAuto, func() {
			p.OnClose()
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "widgets.pet", Target: "widgets.pet"})
		}))
	}

	tabs := kit.SegmentedBar("pets-tab", []kit.SegmentOption{
		{Label: "Installed", Value: "installed"},
		{Label: "Index", Value: "index"},
		{Label: "Hatch", Value: "hatch"},
	}, tab, func(v string) {
		updateData(func(d *petsData) { d.Err, d.Refetched = "", nil })
		setTab(v)
	})
	head := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            1,
		FlexShrink:     style.Off,
	}, append([]element.Node{tabs}, headActs...)...)

	mainModal := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "pets-dialog",
		Title:     "Pets",
		MaxWidth:  84,
		SubHeader: head,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("pets-dlg-close", "Close", style.ToneAuto, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))

	var openPet *petv1.Pet
	if openPetID != "" {
		for _, pt := range data.List.GetPets() {
			if pt.GetName() == openPetID {
				openPet = pt
				break
			}
		}
	}
	var petDlgNode, hatchDlgNode element.Node
	if openPet != nil {
		petDlgNode = petDialog(petDialogProps{
			Runtime:  p.Runtime,
			Pet:      openPet,
			OnClose:  func() { setOpenPetID("") },
			OnNotice: p.OnNotice,
		})
	}
	if openHatch != "" {
		hatchDlgNode = petHatchDialog(petHatchDialogProps{
			Runtime:  p.Runtime,
			ID:       openHatch,
			OnClose:  func() { setOpenHatch("") },
			OnNotice: p.OnNotice,
		})
	}
	return component.Col(component.Props{}, mainModal, petDlgNode, hatchDlgNode)
})

type petDialogProps struct {
	Runtime  *rt.Runtime
	Pet      *petv1.Pet
	OnClose  func()
	OnNotice func(string)
}

type petState struct {
	Rev     uint64
	Busy    bool
	Err     string
	Loaded  bool
	Picture *petPicture
}

// petDialog shows one installed pet with rename, export, and remove.
var petDialog = component.New(func(c *state.Ctx, p petDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(petState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	pet := p.Pet
	name := pet.GetName()
	mode, setMode := state.UseState(c, "")
	title, setTitle := state.UseState(c, petTitle(pet))
	home, _ := os.UserHomeDir()
	path, setPath := state.UseState(c, filepath.Join(home, name+".zip"))
	overwrite, setOverwrite := state.UseState(c, false)

	update := func(fn func(*petState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Pet == nil {
			update(func(s *petState) { s.Loaded = true })
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Pet.Thumb(bg, &petv1.ThumbRequest{Name: name})
			var pic *petPicture
			if err == nil && resp.GetOk() {
				pic = decodePetPicture("", resp.GetPng())
			}
			update(func(s *petState) { s.Loaded, s.Picture = true, pic })
		}()
		return cancel
	}, state.On(name, pet.GetRevision()))

	run := func(call func(context.Context) (string, error)) {
		if svcs == nil || svcs.Pet == nil || snap.Busy {
			return
		}
		update(func(s *petState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			msg, err := call(bg)
			update(func(s *petState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
			if err != nil {
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(msg)
			}
			p.OnClose()
		}()
	}
	rename := func() {
		next := strings.TrimSpace(title)
		if next == "" {
			update(func(s *petState) { s.Err = "Name is required" })
			return
		}
		run(func(bg context.Context) (string, error) {
			resp, err := svcs.Pet.Rename(bg, &petv1.RenameRequest{Name: name, Title: next})
			return "Renamed to " + petTitle(resp.GetPet()), err
		})
	}
	export := func() {
		target, ow := fsx.ExpandHome(strings.TrimSpace(path)), overwrite
		if target == "" {
			update(func(s *petState) { s.Err = "File path is required" })
			return
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(p.Runtime.CWD(), target)
		}
		run(func(bg context.Context) (string, error) {
			resp, err := svcs.Pet.Export(bg, &petv1.NameRequest{Name: name})
			if err != nil {
				return "", err
			}
			if fi, statErr := os.Stat(target); statErr == nil && fi.IsDir() {
				target = filepath.Join(target, filepath.Base(resp.GetFile()))
			}
			if _, statErr := os.Lstat(target); statErr == nil && !ow {
				return "", errors.New(target + " already exists")
			}
			return "Exported to " + target, fsx.Write(target, resp.GetData(), 0o644)
		})
	}

	back := kit.SecondaryBtn("pet-back", "Back", style.ToneAuto, func() {
		update(func(s *petState) { s.Err = "" })
		setMode("")
	})
	setTitleClear := func(v string) {
		update(func(s *petState) { s.Err = "" })
		setTitle(v)
	}
	setPathClear := func(v string) {
		update(func(s *petState) { s.Err = "" })
		setPath(v)
	}
	var body, actions []element.Node
	switch mode {
	case "rename":
		body = append(body, petInput(t, "pet-title", "Name", petTitle(pet), title, true, snap.Busy, setTitleClear, rename))
		actions = append(actions, back, kit.PrimaryBtn("pet-rename-save", "Rename", style.Primary, rename))
	case "export":
		body = append(body,
			petInput(t, "pet-export-path", "Save to", name+".zip", path, true, snap.Busy, setPathClear, export),
			component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
				component.Text("Overwrite existing file", style.Style{FG: t.FG}),
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "pet-export-overwrite", Disabled: snap.Busy},
						Value: state.Bind(overwrite, setOverwrite),
					},
				}),
			),
		)
		actions = append(actions, back, kit.PrimaryBtn("pet-export-save", "Export", style.Primary, export))
	default:
		origin := "Local file"
		switch {
		case pet.GetHatched():
			origin = "Hatched"
		case pet.GetEntry() != "":
			origin = "Index · " + pet.GetEntry()
		case pet.GetFrom() != "":
			origin = pet.GetFrom()
		}
		looks := "No"
		if pet.GetLooks() {
			looks = "Yes"
		}
		facts := []element.Node{
			petFact(t, "ID", name),
			petFact(t, "Source", origin),
			petFact(t, "Animations", fmt.Sprintf("%d", len(pet.GetRows()))),
			petFact(t, "Gaze poses", looks),
		}
		if pet.GetFrameWidth() > 0 {
			facts = append(facts, petFact(t, "Frame", fmt.Sprintf("%d×%d px", pet.GetFrameWidth(), pet.GetFrameHeight())))
		}
		if d := strings.TrimSpace(pet.GetDescription()); d != "" {
			facts = append(facts, component.Text(d, style.Style{FG: t.FG, Padding: style.Edges{Top: 1}, TextWrap: style.WrapWord}))
		}
		var pic element.Node
		switch {
		case !snap.Loaded:
			pic = kit.LoadingRow(t, "Loading image...")
		case snap.Picture == nil:
			pic = component.Text("No image", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
		default:
			pic = petImage(petTitle(pet), snap.Picture, 9)
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 3, AlignItems: style.Center},
			component.Col(component.Props{
				MinWidth:       style.Cells(18),
				Height:         style.Cells(9),
				AlignItems:     style.Center,
				JustifyContent: style.Center,
				FlexShrink:     style.Off,
			}, pic),
			component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, facts...),
		))
		actions = append(actions,
			kit.SecondaryBtn("pet-rename", "Rename", style.ToneAuto, func() { setMode("rename") }),
			kit.SecondaryBtn("pet-export", "Export", style.ToneAuto, func() { setMode("export") }),
			kit.SecondaryBtn("pet-remove", "Remove", style.Danger, func() { setMode("remove") }),
		)
	}
	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Working..."))
	}
	if snap.Err != "" {
		body = append(body, petErrPanel(t, snap.Err))
	}
	mainDlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "pet-dialog",
		Title:    petTitle(pet),
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if mode == "remove" {
		msg := "This permanently deletes " + petTitle(pet) + " from the server."
		if pet.GetDownloaded() {
			msg = "This removes " + petTitle(pet) + " from the server. You can install it again later."
		}
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pet-remove-confirm",
			Title:        "Remove " + petTitle(pet) + "?",
			Message:      msg,
			ConfirmLabel: "Remove",
			OnCancel:     func() { setMode("") },
			OnConfirm: func() {
				setMode("")
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Pet.Remove(bg, &petv1.NameRequest{Name: name})
					if err == nil && !resp.GetRemoved() {
						return petTitle(pet) + " was already removed", nil
					}
					return "Removed " + petTitle(pet), err
				})
			},
		})
	}
	return component.Col(component.Props{}, mainDlg, confirmNode)
})

func petFact(t style.Theme, label, value string) element.Node {
	return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start},
		component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(11), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}
