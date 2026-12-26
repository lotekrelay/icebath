package views

import (
	"cmp"
	"context"
	"errors"
	"image"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	petv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/pet"
)

// petView lists the companion pets the server keeps and the catalog pets, and shows the chosen pet's look.
func petView() View {
	return View{
		Target: "pet", Also: []string{"pets"}, Title: "Pets", About: "The companion pets this server keeps: see, install, rename, export and remove them",
		Group: GroupExtend, Words: "companion mascot sprite petdex",
		Render: func(open Open) m.Node { return petPage(open) },
	}
}

// hatchView lists the profile's hatches and draws a pet from a description, with its looks to pick from.
func hatchView() View {
	return View{
		Target: "hatch", Title: "Hatch a pet", About: "Draw a new companion pet from a description, pick its look and keep it",
		Group: GroupExtend, Words: "companion draw generate create pet looks",
		Render: func(open Open) m.Node { return hatchPage(open) },
	}
}

// The pets view's tabs.
const (
	petInstalled = "installed"
	petIndex     = "index"
)

// petAsked is what the argument the pets view opened with asks for.
type petAsked struct {
	// tab is the tab to show first, and choose the pet to choose there
	tab, choose string
	// query narrows the catalog
	query string
	// install is what to install as the view opens
	install string
}

// petAsk reads the /pet argument for the view: index and its words show the catalog, install installs, and info, rename, remove and
// export choose their pet.
func petAsk(argument string) petAsked {
	head, rest, _ := strings.Cut(strings.TrimSpace(argument), " ")
	rest = strings.TrimSpace(rest)
	asked := petAsked{tab: petInstalled}
	switch strings.ToLower(head) {
	case "index", "gallery", "browse", "all":
		asked.tab, asked.query = petIndex, rest
	case "install", "add":
		if rest == "" {
			asked.tab = petIndex
		} else {
			asked.install = rest
		}
	case "info", "rename", "remove", "uninstall", "export":
		asked.choose, _, _ = strings.Cut(rest, " ")
	}
	return asked
}

// petAt is the tab the pets view shows and the pet to choose in it.
type petAt struct {
	// tab is the tab that shows
	tab string
	// choose is the name of the pet to choose
	choose string
}

// petTab is the input every pets tab draws from.
type petTab struct {
	// frame is the frame both tabs share
	frame kit.PageProps
	// asked is the view's opening argument
	asked petAsked
	// at is where the view is
	at petAt
	// install installs the pet text names, and ask asks what to install
	install func(text string)
	ask     func()
}

// petPage draws the pets view: the installed pets, or the catalog.
var petPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	asked := petAsk(open.Argument)
	at, setAt := m.UseState(c, petAt{tab: asked.tab, choose: asked.choose})
	install := func(text string) {
		var installed *petv1.PetResponse
		run.Do(w.T("Pets"), func(ctx context.Context, _ core.Conn) error {
			client := app.Client()
			if client == nil {
				return core.ErrOffline
			}
			var err error
			installed, err = client.InstallPet(ctx, "", strings.TrimSpace(text), app.Folder)
			return err
		}, func() {
			name := installed.GetPet().GetName()
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pets"),
				Text: w.T("%s is installed.", cmp.Or(installed.GetPet().GetTitle(), name))})
			setAt(petAt{tab: petInstalled, choose: name})
		})
	}
	ask := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Install a pet"), Hint: w.T("A catalog name, an address or ~/pets/fox.zip"), Action: w.T("Install"),
				About: w.T("A catalog name, an address that serves a pet zip, a pet.json or a sprite sheet, or a local file on this host."),
				Close: close,
				Submit: func(ctx context.Context, text string) error {
					client := app.Client()
					if client == nil {
						return core.ErrOffline
					}
					installed, err := client.InstallPet(ctx, "", strings.TrimSpace(text), app.Folder)
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pets"),
						Text: w.T("%s is installed.", cmp.Or(installed.GetPet().GetTitle(), installed.GetPet().GetName()))})
					setAt(petAt{tab: petInstalled, choose: installed.GetPet().GetName()})
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if asked.install != "" {
			install(asked.install)
		}
		return nil
	}, m.OnMount)
	tab := petTab{
		frame: kit.PageProps{Title: w.T("Pets"), Tab: at.tab, Close: open.Close, Busy: run.Busy,
			Tabs:  []kit.Tab{{ID: petInstalled, Title: w.T("Installed")}, {ID: petIndex, Title: w.T("Catalog")}},
			OnTab: func(id string) { setAt(petAt{tab: id}) }},
		asked: asked, at: at, install: install, ask: ask,
	}
	var body m.Node
	if at.tab == petIndex {
		body = petIndexTab(tab)
	} else {
		body = petInstalledTab(tab)
	}
	return m.Box(m.Props{Key: at.tab + "\x00" + at.choose, Style: kit.Fill()}, body)
})

// petShown is one installed tab row: a pet, or a pet folder that could not be loaded.
type petShown struct {
	// pet is the installed pet, and nil means a broken folder
	pet *petv1.Pet
	// broken is the folder that could not be loaded, and nil means a pet
	broken *petv1.Broken
}

// petMoves are one pet's sprite sheet moves, cut to the box around every frame.
type petMoves struct {
	// key identifies the moves' sheet by the pet and its revision
	key string
	// states are the moves with frames, in sheet order, and frames holds each move's frames
	states []pet.State
	frames map[pet.State][]*image.NRGBA
}

// petInstalledTab lists the installed pets and the pet folders that could not be loaded, and shows the chosen pet moving.
var petInstalledTab = m.Component(func(c *m.Ctx, p petTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	chosen, setChosen := m.UseState(c, (*petv1.Pet)(nil))
	move, setMove := m.UseState(c, 0)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*petv1.ListResponse, error) {
		return petv1connect.NewPetServiceClient(conn).List(ctx, &petv1.ListRequest{})
	}, []string{"pet"})
	moves := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (petMoves, error) {
		if chosen == nil || strings.HasSuffix(chosen.GetRevision(), ":changing") {
			return petMoves{}, nil
		}
		answer, err := petv1connect.NewPetServiceClient(conn).Sheet(ctx, &petv1.SheetRequest{Name: chosen.GetName()})
		if err != nil {
			return petMoves{}, err
		}
		return petCut(chosen.GetName()+"\x00"+chosen.GetRevision(), answer.GetData(), answer.GetPet().GetBounds())
	}, nil, chosen.GetName(), chosen.GetRevision())

	items := make([]petShown, 0, len(listed.Value.GetPets())+len(listed.Value.GetBroken()))
	for _, one := range listed.Value.GetPets() {
		items = append(items, petShown{pet: one})
	}
	for _, broken := range listed.Value.GetBroken() {
		items = append(items, petShown{broken: broken})
	}
	refetch := func() {
		var answer *petv1.RefetchResponse
		run.Do(w.T("Pets"), func(ctx context.Context, conn core.Conn) error {
			var err error
			answer, err = petv1connect.NewPetServiceClient(conn).Refetch(ctx, &petv1.RefetchRequest{RequestId: uuid.NewString()})
			return err
		}, listed.Reload, func() {
			lines := make([]string, 0, len(answer.GetFetched())+len(answer.GetFailed()))
			for _, name := range answer.GetFetched() {
				lines = append(lines, "- **"+name+"**: "+w.T("downloaded again"))
			}
			for _, failed := range answer.GetFailed() {
				lines = append(lines, "- **"+failed.GetName()+"**: "+failed.GetWhy())
			}
			if len(lines) == 0 {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pets"), Text: w.T("Every downloaded pet has its files.")})
				return
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Downloaded again"), Prose: strings.Join(lines, "\n"), Failed: len(answer.GetFailed()) > 0,
					Close: close})
			})
		})
	}
	page := p.frame
	page.Busy = page.Busy || run.Busy || (listed.Loading && listed.Ready)
	page.Note = w.N(len(listed.Value.GetPets()), "%d pet", "%d pets", len(listed.Value.GetPets()))
	if folder := listed.Value.GetFolder(); folder != "" {
		page.Note = w.T("%s in %s", page.Note, kit.Tilde(folder))
	}
	downloaded := false
	for _, one := range listed.Value.GetPets() {
		downloaded = downloaded || one.GetDownloaded()
	}
	page.Actions = []kit.Action{
		{Key: "i", Title: w.T("install"), Run: p.ask},
		{Key: "n", Title: w.T("hatch"), Run: func() { nav.Open("hatch", "") }},
		{Key: "u", Title: w.T("redownload"), Off: off(!downloaded, w.T("No installed pet came from a download.")), Run: refetch},
		{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("pet") }},
	}
	return kit.Browse(kit.BrowseProps[petShown]{
		Page:   page,
		ID:     "pets",
		Items:  items,
		Choose: p.at.choose,
		Chosen: func(x petShown) {
			if x.pet.GetName() != chosen.GetName() {
				setMove(0)
			}
			setChosen(x.pet)
		},
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No pet yet"),
			About:  w.T("A companion pet keeps you company while the agent works. Install a pet from the catalog, or hatch your own."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: func() { p.frame.OnTab(petIndex) }}},
		Row: func(x petShown) kit.Row {
			if x.broken != nil {
				return kit.Row{Key: x.broken.GetName(), Title: x.broken.GetName(), Note: x.broken.GetWhy(), Tone: core.ToneError, Dim: true,
					Group: w.T("Could not be loaded")}
			}
			one := x.pet
			row := kit.Row{Key: one.GetName(), Title: cmp.Or(one.GetTitle(), one.GetName()), Note: kit.OneLine(one.GetDescription()), Plain: true}
			switch {
			case one.GetHatched():
				row.Badge = w.T("hatched")
			case one.GetDownloaded():
				row.Badge = w.T("downloaded")
			}
			return row
		},
		Detail: func(x petShown) m.Node {
			if x.broken != nil {
				return kit.Heading(th, x.broken.GetName(), x.broken.GetWhy())
			}
			one := x.pet
			var look m.Node
			if chosen.GetName() == one.GetName() && moves.Value.key != "" && len(moves.Value.states) > 0 {
				state := moves.Value.states[move%len(moves.Value.states)]
				look = m.Col(m.Props{Style: m.NewStyle().Align(m.AlignCenter).WPct(100)},
					petLook(petLookProps{key: moves.Value.key + "\x00" + string(state), frames: moves.Value.frames[state], ms: one.GetFrameMs(),
						cols: 28, rows: 14}),
					m.Text(petMove(w, state), kit.Line().FGColor(th.FGSecondary)))
			}
			made := w.T("Your own")
			switch {
			case one.GetHatched():
				made = w.T("Hatched here")
			case one.GetDownloaded():
				made = w.T("Downloaded")
			}
			lines := make([]string, 0, len(pet.States))
			for _, state := range pet.States {
				row, ok := one.GetStates()[string(state)]
				if !ok || row < 0 || int(row) >= len(one.GetRows()) {
					continue
				}
				name := one.GetRows()[row]
				lines = append(lines, w.T("%s: row %s, %s", petMove(w, state), name, w.N(one.GetFrames()[name], "%d frame", "%d frames", one.GetFrames()[name])))
			}
			looks := ""
			if one.GetLooks() {
				looks = w.T("Yes, in 16 poses")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(one.GetTitle(), one.GetName()), one.GetDescription()),
				look,
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: one.GetName(), Code: true},
					{Name: w.T("Made"), Value: made},
					{Name: w.T("From"), Value: one.GetFrom(), Code: true},
					{Name: w.T("Catalog entry"), Value: one.GetEntry()},
					{Name: w.T("Looks around"), Value: looks},
					{Name: w.T("Frame size"), Value: petSize(w, one.GetFrameWidth(), one.GetFrameHeight())},
					{Name: w.T("Sheet"), Value: petSize(w, one.GetColumns(), one.GetSheetRows())},
					{Name: w.T("Frame time"), Value: petTook(one.GetFrameMs())},
				}),
				kit.Part(th, w.As("animation", "Moves"), kit.Items(th, core.ToneInfo, lines...)),
				kit.Quiet(th, moves.Problem),
			)
		},
		Actions: func(x petShown) []kit.Action {
			name := cmp.Or(x.pet.GetName(), x.broken.GetName())
			title := cmp.Or(x.pet.GetTitle(), name)
			remove := kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the pet %s?", title), Danger: true, Action: w.T("Remove"), Close: close,
						About: w.T("Its folder and sprite sheet are deleted from the server, for every profile."),
						Run: func(ctx context.Context) error {
							_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.RemoveResponse, error) {
								return petv1connect.NewPetServiceClient(conn).Remove(ctx, &petv1.NameRequest{Name: name})
							})
							if err == nil {
								listed.Reload()
							}
							return err
						}})
				})
			}}
			if x.broken != nil {
				return []kit.Action{remove}
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("next move"), Main: true, Off: off(len(moves.Value.states) < 2, w.T("This pet has one move.")),
					Run: func() { setMove(move + 1) }},
				{Key: "r", Title: w.T("rename"), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", title), Value: title, Action: w.T("Rename"), Close: close,
							Submit: func(ctx context.Context, to string) error {
								renamed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.PetResponse, error) {
									return petv1connect.NewPetServiceClient(conn).Rename(ctx, &petv1.RenameRequest{Name: name, Title: strings.TrimSpace(to),
										RequestId: uuid.NewString()})
								})
								if err == nil {
									setChosen(renamed.GetPet())
									listed.Reload()
								}
								return err
							}})
					})
				}},
				{Key: "x", Title: w.T("export"), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Export %s", title), Value: kit.Tilde(filepath.Join(app.Folder, name+".zip")),
							About: w.T("The pet's folder is saved on this host as a zip file that any icebath instance can install."), Action: w.T("Save"), Close: close,
							Submit: func(ctx context.Context, path string) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.ExportResponse, error) {
									return petv1connect.NewPetServiceClient(conn).Export(ctx, &petv1.NameRequest{Name: name})
								})
								if err != nil {
									return err
								}
								target, folder := extensionsLocal(app.Folder, path)
								if folder {
									target = filepath.Join(target, cmp.Or(answer.GetFile(), name+".zip"))
								}
								if err := fsx.Write(target, answer.GetData(), 0o644); err != nil {
									return errors.New(w.T("The pet cannot be saved to %s: %s.", kit.Tilde(target), skillsReason(err)))
								}
								app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pets"), Text: w.T("Saved %s.", kit.Tilde(target))})
								return nil
							}})
					})
				}},
				remove,
			}
		},
	})
})

// petCut decodes a sprite sheet and cuts each move's frames to bounds, the box around every frame on the sheet.
func petCut(key string, data []byte, bounds *petv1.Rect) (petMoves, error) {
	sheet, err := pet.Decode(data)
	if err != nil {
		return petMoves{}, err
	}
	box := image.Rect(int(bounds.GetX()), int(bounds.GetY()), int(bounds.GetX()+bounds.GetWidth()), int(bounds.GetY()+bounds.GetHeight()))
	moves := petMoves{key: key, frames: map[pet.State][]*image.NRGBA{}}
	states := append([]pet.State(nil), pet.States...)
	if sheet.CanLook() {
		states = append(states, pet.Look)
	}
	for _, state := range states {
		frames := sheet.Frames(state)
		if len(frames) == 0 {
			continue
		}
		cut := make([]*image.NRGBA, 0, len(frames))
		for _, frame := range frames {
			if !box.Empty() && box.In(frame.Bounds()) {
				cut = append(cut, pet.NRGBA(frame.SubImage(box)))
			} else {
				cut = append(cut, frame)
			}
		}
		moves.states = append(moves.states, state)
		moves.frames[state] = cut
	}
	return moves, nil
}

// petSize formats two dimensions, or returns empty when unknown.
func petSize(w *lang.Language, across, down int32) string {
	if across <= 0 || down <= 0 {
		return ""
	}
	return w.T("%s by %s", w.Number(across), w.Number(down))
}

// petTook says how long a frame plays, and nothing when it is not known.
func petTook(ms int32) string {
	if ms <= 0 {
		return ""
	}
	return kit.Took(time.Duration(ms) * time.Millisecond)
}

// petLookProps configure a pet's animation.
type petLookProps struct {
	// key identifies the frames, and changes whenever they change
	key string
	// frames are the images the move plays, in order
	frames []*image.NRGBA
	// ms is how long each frame plays, in milliseconds
	ms int32
	// cols and rows are the image's size in character cells
	cols, rows int
}

// petLook draws a pet's move as an image where the terminal supports images and with characters where it does not, cycling
// through frames unless animations are turned off.
var petLook = m.Component(func(c *m.Ctx, p petLookProps) m.Node {
	app := kit.UseApp(c)
	prefs := m.UseStore(c, app.Prefs)
	at, setAt := m.UseUpdater(c, 0)
	buffers := m.UseMemo(c, func() []*m.Framebuffer {
		out := make([]*m.Framebuffer, 0, len(p.frames))
		for _, frame := range p.frames {
			out = append(out, m.FramebufferFromImage(frame))
		}
		return out
	}, p.key)
	pace := time.Duration(max(p.ms, 60)) * time.Millisecond
	if prefs.Still || len(buffers) < 2 {
		pace = 0
	}
	m.UseInterval(c, pace, func() { setAt(func(n int) int { return n + 1 }) })
	style := m.NewStyle().W(p.cols).H(p.rows).Fixed()
	if len(buffers) == 0 {
		return m.Box(m.Props{Style: style})
	}
	return m.ImageView(m.ImageViewProps{Framebuffer: buffers[at%len(buffers)], Fit: m.FitContain, Style: style})
})

// petIndexTab lists the catalog pets with the chosen pet's first frame, and installs them.
var petIndexTab = m.Component(func(c *m.Ctx, p petTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	run := kit.UseRun(c)
	fresh, setFresh := m.UseState(c, 0)
	chosen, setChosen := m.UseState(c, "")
	index := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*petv1.IndexResponse, error) {
		return petv1connect.NewPetServiceClient(conn).Index(ctx, &petv1.IndexRequest{Fresh: fresh > 0, Query: p.asked.query})
	}, []string{"pet"}, fresh)
	thumb := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*image.NRGBA, error) {
		if chosen == "" {
			return nil, nil
		}
		answer, err := petv1connect.NewPetServiceClient(conn).Thumb(ctx, &petv1.ThumbRequest{Name: chosen})
		if err != nil || !answer.GetOk() {
			return nil, err
		}
		img, _, err := pet.ReadLook(answer.GetPng())
		return img, err
	}, nil, chosen)
	entries := slices.Clone(index.Value.GetEntries())
	// The catalog's two groups get headings only when both have pets, since one heading over every pet says nothing.
	mixed := slices.ContainsFunc(entries, func(e *petv1.Entry) bool { return e.GetCurated() }) &&
		slices.ContainsFunc(entries, func(e *petv1.Entry) bool { return !e.GetCurated() })
	if mixed {
		slices.SortStableFunc(entries, func(a, b *petv1.Entry) int { return petRank(a) - petRank(b) })
	}
	page := p.frame
	page.Busy = page.Busy || run.Busy || (index.Loading && index.Ready)
	page.Note = w.N(len(entries), "%s pet", "%s pets", w.Number(len(entries)))
	if p.asked.query != "" {
		page.Note = w.T("%s matching %s", page.Note, p.asked.query)
	}
	if from, err := url.Parse(index.Value.GetIndex()); err == nil && from.Host != "" {
		page.Note = w.T("%s from %s", page.Note, from.Host)
	}
	page.Actions = []kit.Action{
		{Key: "i", Title: w.T("install from elsewhere"), Run: p.ask},
		{Key: "R", Title: w.T("refresh"), Run: func() { setFresh(fresh + 1) }},
	}
	return kit.Browse(kit.BrowseProps[*petv1.Entry]{
		Page:   page,
		ID:     "pets-index",
		Items:  entries,
		Choose: p.at.choose,
		Chosen: func(e *petv1.Entry) { setChosen(e.GetName()) },
		Empty: kit.EmptyProps{Loading: !index.Ready && index.Problem == "", Problem: index.Problem, Title: w.T("The catalog lists nothing"),
			About:  w.T("This profile's pet catalog does not list a pet right now. A pet still installs from an address or a file."),
			Action: &kit.Action{Title: w.T("Install from elsewhere"), Run: p.ask}},
		Row: func(e *petv1.Entry) kit.Row {
			row := kit.Row{Key: e.GetName(), Title: cmp.Or(e.GetTitle(), e.GetName()), Note: strings.TrimSpace(e.GetKind() + "  " + e.GetBy()), Plain: true}
			if mixed {
				row.Group = petKind(w, e.GetCurated())
			}
			if e.GetInstalled() {
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("installed")
			}
			return row
		},
		Detail: func(e *petv1.Entry) m.Node {
			var look m.Node
			if chosen == e.GetName() && thumb.Value != nil {
				look = m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyCenter)},
					m.ImageView(m.ImageViewProps{Framebuffer: m.FramebufferFromImage(thumb.Value), Fit: m.FitContain,
						Style: m.NewStyle().W(20).H(10).Fixed()}))
			}
			installed := ""
			if e.GetInstalled() {
				installed = w.T("Yes")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(e.GetTitle(), e.GetName()), e.GetKind()),
				look,
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: e.GetName(), Code: true},
					{Name: w.T("By"), Value: e.GetBy()},
					{Name: w.T("Installed"), Value: installed, Tone: core.ToneGood},
				}),
			)
		},
		Actions: func(e *petv1.Entry) []kit.Action {
			name := e.GetName()
			if !e.GetInstalled() {
				return []kit.Action{{Key: "enter", Title: w.T("install"), Main: true, Run: func() { p.install(name) }}}
			}
			return []kit.Action{{Key: "enter", Title: w.T("reinstall"), Run: func() {
				run.Do(w.T("Pets"), func(ctx context.Context, conn core.Conn) error {
					_, err := petv1connect.NewPetServiceClient(conn).Install(ctx, &petv1.InstallRequest{Entry: name, Force: true,
						RequestId: uuid.NewString()})
					return err
				}, func() {
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pets"), Text: w.T("Reinstalled %s.", cmp.Or(e.GetTitle(), name))})
				})
			}}}
		},
	})
})

// petRank returns where a catalog pet's group comes: the pets the catalog picked first.
func petRank(entry *petv1.Entry) int {
	if entry.GetCurated() {
		return 0
	}
	return 1
}

// petKind returns a catalog pet's group heading.
func petKind(w *lang.Language, curated bool) string {
	if curated {
		return w.T("Picked by the catalog")
	}
	return w.T("Shared by others")
}

// hatchPage lists the profile's hatches, follows the chosen hatch while it draws, shows its looks to pick from and its moves once
// hatched, and starts, picks, keeps, resumes and discards hatches.
var hatchPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	focus, setFocus := m.UseState(c, "")
	chosen, setChosen := m.UseState(c, "")
	hatches := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*petv1.HatchesResponse, error) {
		return petv1connect.NewPetServiceClient(conn).Hatches(ctx, &petv1.HatchesRequest{})
	}, []string{"hatches"})
	var listedHatch *petv1.Hatching
	for _, hatch := range hatches.Value.GetHatches() {
		if hatch.GetId() == chosen {
			listedHatch = hatch
		}
	}
	live, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*petv1.Hatching)) func() {
		client := app.Client()
		if client == nil || chosen == "" || listedHatch.GetEnded() {
			return nil
		}
		return client.FollowHatch(ctx, &petv1.HatchIdRequest{Id: chosen}, each, icebath.FollowOptions{}).Stop
	}, chosen, listedHatch.GetEnded())
	current := listedHatch
	if live != nil && live.GetId() == chosen {
		current = live
	}
	drawn := make([]string, 0, len(current.GetDrawn()))
	for _, look := range current.GetDrawn() {
		drawn = append(drawn, strconv.Itoa(int(look)))
	}
	looks := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*image.NRGBA, error) {
		if current == nil || len(drawn) == 0 {
			return nil, nil
		}
		service := petv1connect.NewPetServiceClient(conn)
		imgs := make([]*image.NRGBA, 0, len(current.GetDrawn()))
		for _, look := range current.GetDrawn() {
			answer, err := service.Look(ctx, &petv1.LookRequest{Id: current.GetId(), Look: look, Crop: true})
			if err != nil {
				return nil, err
			}
			img, _, err := pet.ReadLook(answer.GetData())
			if err != nil {
				return nil, err
			}
			imgs = append(imgs, img)
		}
		return imgs, nil
	}, nil, current.GetId(), strings.Join(drawn, ","))
	hatched := current.GetState() == "ready" || current.GetState() == "kept"
	sheet := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (petMoves, error) {
		if !hatched {
			return petMoves{}, nil
		}
		answer, err := petv1connect.NewPetServiceClient(conn).Look(ctx, &petv1.LookRequest{Id: current.GetId(), Sheet: true})
		if err != nil {
			return petMoves{}, err
		}
		return petCut(current.GetId(), answer.GetData(), nil)
	}, nil, current.GetId(), hatched)

	start := func(concept string) {
		var quote *petv1.QuoteResponse
		var style, count, looking *configv1.Setting
		run.Do(w.T("Pets"), func(ctx context.Context, conn core.Conn) error {
			var err error
			if quote, err = petv1connect.NewPetServiceClient(conn).Quote(ctx, &petv1.QuoteRequest{}); err != nil {
				// A hatch the server cannot price is still asked for, and the form says why the price is missing.
				quote = &petv1.QuoteResponse{Problem: app.Say(err)}
			}
			config := configv1connect.NewConfigServiceClient(conn)
			read := func(key string) *configv1.Setting {
				answer, err := config.Get(ctx, &configv1.GetRequest{Key: key})
				if err != nil {
					return nil
				}
				return answer.GetSetting()
			}
			style, count, looking = read("pet.hatch.style"), read("pet.hatch.looks"), read("pet.hatch.looking")
			return nil
		}, func() {
			nav.Ask(func(close func()) m.Node {
				return hatchForm(w, quote, style, count, looking, concept, close, func(ctx context.Context, request *petv1.HatchRequest) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.HatchResponse, error) {
						return petv1connect.NewPetServiceClient(conn).Hatch(ctx, request)
					})
					if err != nil {
						return err
					}
					setFocus(answer.GetHatch().GetId())
					hatches.Reload()
					return nil
				})
			})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		head, _, _ := strings.Cut(strings.TrimSpace(open.Argument), " ")
		switch strings.ToLower(head) {
		case "", "status", "stop", "cancel", "discard", "pick", "another", "keep", "resume":
		default:
			start(strings.TrimSpace(open.Argument))
		}
		return nil
	}, m.OnMount)

	choose := focus
	if choose == "" {
		for _, hatch := range hatches.Value.GetHatches() {
			if !hatch.GetEnded() {
				choose = hatch.GetId()
				break
			}
		}
	}
	act := func(call func(ctx context.Context, service petv1connect.PetServiceClient) error) {
		run.Do(w.T("Pets"), func(ctx context.Context, conn core.Conn) error {
			return call(ctx, petv1connect.NewPetServiceClient(conn))
		}, hatches.Reload)
	}
	ready := "wait"
	if hatches.Ready {
		ready = "ready"
	}
	return m.Box(m.Props{Key: focus + "\x00" + ready, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*petv1.Hatching]{
		Page: kit.PageProps{Title: w.T("Hatch a pet"), Close: open.Close, Busy: run.Busy || (hatches.Loading && hatches.Ready),
			Note: w.N(len(hatches.Value.GetHatches()), "%d hatch", "%d hatches", len(hatches.Value.GetHatches())),
			Actions: []kit.Action{
				{Key: "n", Title: w.T("new"), Run: func() { start("") }},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("pet.hatch") }},
			}},
		ID:     "hatches",
		Items:  hatches.Value.GetHatches(),
		Choose: choose,
		Chosen: func(h *petv1.Hatching) { setChosen(h.GetId()) },
		Wide:   true,
		Empty: kit.EmptyProps{Loading: !hatches.Ready && hatches.Problem == "", Problem: hatches.Problem, Title: w.T("No pet hatched yet"),
			About:  w.T("Describe a pet, and icebath draws a few looks for you to pick from, then every move it makes."),
			Action: &kit.Action{Title: w.T("Hatch a pet"), Run: func() { start("") }}},
		Row: func(h *petv1.Hatching) kit.Row {
			if h.GetId() == chosen && current != nil {
				h = current
			}
			running := h.GetState() == "drawing" || h.GetState() == "hatching"
			return kit.Row{Key: h.GetId(), Title: cmp.Or(h.GetTitle(), kit.OneLine(h.GetConcept())), Note: kit.Since(w, memoryAt(h.GetUpdated())),
				Badge: hatchState(w, h.GetState()), Tone: hatchTone(h.GetState()), Busy: running,
				Dim: h.GetState() == "cancelled" || h.GetState() == "discarded"}
		},
		Detail: func(h *petv1.Hatching) m.Node {
			if h.GetId() == chosen && current != nil {
				h = current
			}
			var progress m.Node
			if !h.GetEnded() && h.GetPhaseTotal() > 0 {
				progress = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
					kit.Meter(th, float64(h.GetPhaseDone())/float64(h.GetPhaseTotal()), 24),
					m.Text(w.T("%s of %s", w.Number(h.GetPhaseDone()), w.Number(h.GetPhaseTotal())), kit.Line().FGColor(th.FGSecondary)))
			}
			var previews m.Node
			if h.GetId() == chosen && len(looks.Value) > 0 && !hatched {
				cells := make([]m.Node, 0, len(looks.Value))
				for n, img := range looks.Value {
					label := w.T("Look %s", w.Number(n+1))
					ink := th.FGSecondary
					if n < len(h.GetDrawn()) && h.GetDrawn()[n] == h.GetPicked() {
						label, ink = w.T("Look %s, picked", w.Number(n+1)), th.Primary
					}
					cells = append(cells, m.Col(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().Align(m.AlignCenter)},
						m.ImageView(m.ImageViewProps{Framebuffer: m.FramebufferFromImage(img), Fit: m.FitContain,
							Style: m.NewStyle().W(16).H(8).Fixed()}),
						m.Text(label, kit.Line().FGColor(ink))))
				}
				previews = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2).WrapItems()}, cells...)
			}
			var moving m.Node
			if h.GetId() == chosen && hatched && len(sheet.Value.states) > 0 {
				state := sheet.Value.states[0]
				moving = m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyCenter)},
					petLook(petLookProps{key: sheet.Value.key, frames: sheet.Value.frames[state], ms: int32(pet.Frame / time.Millisecond), cols: 28, rows: 14}))
			}
			looking := ""
			if h.GetLooking() {
				looking = w.T("Yes")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(h.GetTitle(), kit.OneLine(h.GetConcept())), h.GetSummary()),
				progress,
				previews,
				moving,
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: hatchState(w, h.GetState()), Tone: hatchTone(h.GetState())},
					{Name: w.T("Now"), Value: h.GetStep()},
					{Name: w.T("Error"), Value: h.GetError(), Tone: core.ToneError},
					{Name: w.T("Description"), Value: h.GetConcept()},
					{Name: w.T("Style"), Value: h.GetStyle()},
					{Name: w.T("Looks to pick from"), Value: w.Number(h.GetLooks())},
					{Name: w.T("Image service"), Value: strings.TrimSpace(h.GetService() + "  " + h.GetModel())},
					{Name: w.T("Price"), Value: h.GetPrice()},
					{Name: w.T("Images drawn"), Value: w.Number(h.GetImages())},
					{Name: w.T("Poses that look around"), Value: looking},
					{Name: w.T("Pet"), Value: h.GetPet(), Code: true},
					{Name: w.T("Started"), Value: extensionsWhen(w, h.GetCreated())},
					{Name: w.T("Changed"), Value: extensionsWhen(w, h.GetUpdated())},
				}),
				kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, h.GetWarnings()...)),
				kit.Quiet(th, looks.Problem),
				kit.Quiet(th, sheet.Problem),
			)
		},
		Actions: func(h *petv1.Hatching) []kit.Action {
			if h.GetId() == chosen && current != nil {
				h = current
			}
			id, state, title := h.GetId(), h.GetState(), cmp.Or(h.GetTitle(), kit.OneLine(h.GetConcept()))
			acts := []kit.Action{}
			switch state {
			case "picking":
				options := make([]kit.Option, 0, len(h.GetDrawn()))
				for n, look := range h.GetDrawn() {
					options = append(options, kit.Option{Value: strconv.Itoa(int(look)), Title: w.T("Look %s", w.Number(n+1))})
				}
				acts = append(acts,
					kit.Action{Key: "enter", Title: w.T("pick"), Main: true, Off: off(len(options) == 0, w.T("No look is drawn yet.")), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Pick(kit.PickProps{Title: w.T("Pick a look for %s", title), Options: options, Close: close,
								Submit: func(ctx context.Context, value string) error {
									look, _ := strconv.Atoi(value)
									_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.HatchResponse, error) {
										return petv1connect.NewPetServiceClient(conn).Pick(ctx, &petv1.PickRequest{Id: id, Look: int32(look),
											RequestId: uuid.NewString()})
									})
									if err == nil {
										hatches.Reload()
									}
									return err
								}})
						})
					}},
					kit.Action{Key: "t", Title: w.T("another look"), Run: func() {
						act(func(ctx context.Context, service petv1connect.PetServiceClient) error {
							_, err := service.Another(ctx, &petv1.HatchRunRequest{Id: id, RequestId: uuid.NewString()})
							return err
						})
					}})
			case "ready":
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("keep"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Keep %s", title), Value: h.GetTitle(), Action: w.T("Keep"), Close: close,
							About: w.T("The pet is installed under this name, for every profile on the server."),
							Submit: func(ctx context.Context, name string) error {
								kept, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.KeepResponse, error) {
									return petv1connect.NewPetServiceClient(conn).Keep(ctx, &petv1.KeepRequest{Id: id, Title: strings.TrimSpace(name),
										RequestId: uuid.NewString()})
								})
								if err != nil {
									return err
								}
								hatches.Reload()
								nav.Open("pet", "info "+kept.GetPet().GetName())
								return nil
							}})
					})
				}})
			case "stopped", "failed":
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("resume"), Main: true, Run: func() {
					act(func(ctx context.Context, service petv1connect.PetServiceClient) error {
						_, err := service.Resume(ctx, &petv1.HatchRunRequest{Id: id, RequestId: uuid.NewString()})
						return err
					})
				}})
			case "kept":
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("show the pet"), Main: true, Run: func() { nav.Open("pet", "info "+h.GetPet()) }})
			}
			if !h.GetEnded() || state == "failed" {
				stop, about := w.T("stop"), w.T("Drawing stops, and the images drawn so far are deleted.")
				if state == "ready" || state == "failed" || state == "stopped" {
					stop, about = w.T("discard"), w.T("The hatched images are deleted, and the pet is not kept.")
				}
				acts = append(acts, kit.Action{Key: "d", Title: stop, Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("%s %s?", w.Capital(stop), title), About: about, Danger: true,
							Action: w.Capital(stop), Close: close,
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*petv1.HatchResponse, error) {
									return petv1connect.NewPetServiceClient(conn).Discard(ctx, &petv1.HatchIdRequest{Id: id})
								})
								if err == nil {
									hatches.Reload()
								}
								return err
							}})
					})
				}})
			}
			return acts
		},
	}))
})

// hatchForm asks for the pet to hatch: the description, title, style, number of initial looks and whether to draw the poses
// that look around, beside the image service's price. style, count and looking are the settings behind the defaults.
func hatchForm(w *lang.Language, quote *petv1.QuoteResponse, style, count, looking *configv1.Setting, concept string, close func(),
	hatch func(ctx context.Context, request *petv1.HatchRequest) error) m.Node {
	about := w.T("Draws with %s.", cmp.Or(strings.TrimSpace(quote.GetTitle()+" "+quote.GetModel()), quote.GetService()))
	if quote.GetMost() > 0 {
		about = w.T("Draws with %s: %s to %s images, %s each.", cmp.Or(strings.TrimSpace(quote.GetTitle()+" "+quote.GetModel()), quote.GetService()),
			w.Number(quote.GetLeast()), w.Number(quote.GetMost()), cmp.Or(quote.GetPrice(), w.T("price not listed")))
	}
	if quote.GetProblem() != "" {
		about = quote.GetProblem()
	}
	value := func(setting *configv1.Setting) string {
		return strings.Trim(strings.TrimSpace(setting.GetValue()), `"'`)
	}
	styleField := kit.Field{Key: "style", Label: w.T("Style"), Value: value(style), Hint: w.T("Leave it blank for the style the settings give")}
	if options := style.GetOptions(); len(options) > 0 {
		styleField.Kind = kit.FieldChoice
		for _, option := range options {
			styleField.Options = append(styleField.Options, kit.Option{Value: option.GetValue(), Title: option.GetTitle(),
				About: option.GetDescription(), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
		}
	}
	gaze := value(looking)
	if gaze != "true" {
		gaze = "false"
	}
	return kit.Form(kit.FormProps{Title: w.T("Hatch a pet"), About: about, Action: w.T("Hatch"), Close: close,
		Fields: []kit.Field{
			{Key: "concept", Label: w.T("Description"), Kind: kit.FieldLong, Value: concept, Hint: w.T("a sleepy fox in a scarf"), Needed: true},
			{Key: "title", Label: w.T("Name"), Hint: w.T("Leave it blank to take a name from the description")},
			styleField,
			{Key: "looks", Label: w.T("Looks to pick from"), Value: value(count), Hint: "3",
				Help: w.T("Each look is one image the image service draws. Leave blank to use the configured count.")},
			{Key: "looking", Label: w.T("Draw the poses that look around"), Kind: kit.FieldToggle, Value: gaze},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			looks := 0
			if typed := strings.TrimSpace(values["looks"]); typed != "" {
				count, err := strconv.Atoi(typed)
				if err != nil || count < 1 {
					return errors.New(w.T("Type how many looks to pick from as a number, such as 3."))
				}
				looks = count
			}
			gazes := values["looking"] == "true"
			return hatch(ctx, &petv1.HatchRequest{Concept: strings.TrimSpace(values["concept"]), Title: strings.TrimSpace(values["title"]),
				Style: strings.TrimSpace(values["style"]), Looks: int32(looks), Looking: &gazes, RequestId: uuid.NewString()})
		}})
}

// hatchState returns a hatch's state in the window's language.
func hatchState(w *lang.Language, state string) string {
	switch state {
	case "drawing":
		return w.T("drawing looks")
	case "picking":
		return w.T("pick a look")
	case "hatching":
		return w.T("drawing moves")
	case "ready":
		return w.T("ready to keep")
	case "stopped":
		return w.T("stopped")
	case "failed":
		return w.T("failed")
	case "cancelled":
		return w.T("stopped by you")
	case "kept":
		return w.T("kept")
	case "discarded":
		return w.T("discarded")
	}
	return state
}

// hatchTone returns the tone for a hatch's state.
func hatchTone(state string) core.Tone {
	switch state {
	case "ready", "kept":
		return core.ToneGood
	case "picking", "stopped":
		return core.ToneWarn
	case "failed":
		return core.ToneError
	}
	return core.ToneInfo
}

// petMove returns the name of a pet's move in the window's language.
func petMove(w *lang.Language, state pet.State) string {
	switch state {
	case pet.Idle:
		return w.T("Idle")
	case pet.Wave:
		return w.T("Waving")
	case pet.Run:
		return w.T("Running")
	case pet.Failed:
		return w.T("Failed")
	case pet.Review:
		return w.T("Reviewing")
	case pet.Jump:
		return w.T("Jumping")
	case pet.Waiting:
		return w.T("Waiting")
	case pet.Asleep:
		return w.T("Asleep")
	case pet.Look:
		return w.T("Looking around")
	}
	return string(state)
}
