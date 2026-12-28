package pets

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// petPageProps are the props for petPage.
type petPageProps struct {
	name  string      // The pet's name when the page opens
	back  *kit.Action // Returns to the list. Nil for a pushed page.
	leave func()      // Closes the page after the pet is removed
}

// drawn is a loaded sprite sheet together with the pet's data from the same answer.
type drawn struct {
	pet   *petv1.Pet
	data  []byte     // The sheet's file content
	sheet *pet.Sheet // The decoded sheet, or nil if it cannot be read
}

// petPage shows a pet with its moves, its sprite sheet and its details.
var petPage = component.New(func(c *state.Ctx, props petPageProps) element.Node {
	env := kit.Use(c)
	name, setName := state.UseState(c, props.name)
	// The last loaded sheet. The server does not send the sheet's bytes again while they are unchanged.
	had := state.UseMemo(c, func() *atomic.Pointer[drawn] { return &atomic.Pointer[drawn]{} }, state.OnMount)
	loaded := kit.UseQuery(c, func(ctx context.Context) (*drawn, error) {
		last, known := had.Load(), ""
		if last != nil && last.pet.GetName() == name {
			known = last.pet.GetRevision()
		}
		answer, err := service(env).Sheet(ctx, &petv1.SheetRequest{Name: name, Known: known})
		if err != nil {
			return nil, err
		}
		now := &drawn{pet: answer.GetPet(), data: answer.GetData()}
		if len(now.data) == 0 && known != "" {
			now.data, now.sheet = last.data, last.sheet
		} else if sheet, err := pet.Decode(now.data); err == nil {
			now.sheet = sheet
		}
		had.Store(now)
		return now, nil
	}, name)
	useSignals(c, topicPets, loaded.Reload)
	if last := had.Load(); last != nil && !loaded.Loaded && loaded.Err == nil {
		// The pet was renamed and its sheet is loading again. The page keeps showing the previous sheet until the new answer arrives.
		loaded.Value, loaded.Loaded = last, true
	}

	return kit.Load(loaded, func(d *drawn) element.Node {
		actions := petActions(env, d.pet, func(p *petv1.Pet) {
			had.Store(&drawn{pet: p, data: d.data, sheet: d.sheet})
			setName(p.GetName())
		}, props.leave)
		if props.back != nil {
			actions = append([]kit.Action{*props.back}, actions...)
		}
		return kit.Body(kit.BodyProps{About: d.pet.GetDescription(), Actions: actions, Group: titleOf(d.pet)},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(titleOf(d.pet)), kit.Badge(origin(d.pet), style.Primary), kit.Quiet(d.pet.GetName())),
			kit.Tabs("",
				kit.Tab{ID: "moves", Label: kit.T("Moves"), Content: moves(movesProps{sheet: d.sheet, title: titleOf(d.pet)})},
				kit.Tab{ID: "sheet", Label: kit.T("Sprite sheet"), Content: kit.Picture(d.data,
					kit.T("Sprite sheet for %s", titleOf(d.pet)), kit.Fill)},
				kit.Tab{ID: "details", Label: kit.T("Details"), Content: petDetails(d.pet)},
			))
	})
})

// petDetails shows a pet's details and its sheet's layout.
func petDetails(p *petv1.Pet) element.Node {
	var frames, states []string
	for _, row := range p.GetRows() {
		frames = append(frames, fmt.Sprintf("%s %d", kit.Humanize(row), p.GetFrames()[row]))
	}
	for _, s := range pet.States {
		row, ok := p.GetStates()[string(s)]
		if ok && int(row) < len(p.GetRows()) {
			states = append(states, kit.T("%s plays %s", moveLabel(s), kit.Humanize(p.GetRows()[row])))
		}
	}
	slices.Sort(states)
	grid, box, every := "", "", ""
	if p.GetColumns() > 0 {
		grid = kit.T("%d by %d cells of %d by %d pixels", p.GetColumns(), p.GetSheetRows(), p.GetFrameWidth(), p.GetFrameHeight())
		every = kit.T("%d ms", p.GetFrameMs())
	}
	if b := p.GetBounds(); b != nil {
		box = kit.T("%d by %d pixels at %d, %d in each cell", b.GetWidth(), b.GetHeight(), b.GetX(), b.GetY())
	}
	looks := kit.T("None")
	switch {
	case p.GetLooks() && p.GetFront():
		looks = kit.T("All 16 directions, and facing you")
	case p.GetLooks():
		looks = kit.T("All 16 directions")
	}
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}}, kit.Facts(
		kit.Fact{Label: kit.T("Title"), Value: p.GetTitle()},
		kit.Fact{Label: kit.T("Name"), Value: p.GetName()},
		kit.Fact{Label: kit.T("Description"), Value: p.GetDescription()},
		kit.Fact{Label: kit.T("Origin"), Value: origin(p)},
		kit.Fact{Label: kit.T("Downloaded from"), Value: p.GetFrom()},
		kit.Fact{Label: kit.T("Catalog name"), Value: p.GetEntry()},
		kit.Fact{Label: kit.T("Sprite sheet"), Value: grid},
		kit.Fact{Label: kit.T("Frame duration"), Value: every},
		kit.Fact{Label: kit.T("Frames per row"), Value: strings.Join(frames, ", ")},
		kit.Fact{Label: kit.T("Moves"), Value: strings.Join(states, ", ")},
		kit.Fact{Label: kit.T("Looking poses"), Value: looks},
		kit.Fact{Label: kit.T("Visible area"), Value: box},
		kit.Fact{Label: kit.T("Revision"), Value: p.GetRevision()},
	))
}

// movesProps are the props for moves.
type movesProps struct {
	sheet *pet.Sheet // The decoded sheet, or nil if it cannot be read
	title string     // The pet's title
}

// moves shows a list of a sprite sheet's moves and plays the selected move next to it.
var moves = component.New(func(c *state.Ctx, props movesProps) element.Node {
	selected := state.UseBinding(c, state.Default(string(pet.Idle)))
	all := pet.States
	if props.sheet != nil && props.sheet.CanLook() {
		all = append(slices.Clone(all), pet.Look)
	}
	frames := state.UseMemo(c, func() []element.Node { return framesOf(props, pet.State(selected.Get())) },
		state.On(props.sheet, selected.Get(), props.title))
	shown, next := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	every := pet.Frame
	if len(frames) < 2 {
		every = 0
	}
	state.UseInterval(c, every, func() { next(struct{}{}) })
	if len(frames) == 0 {
		return kit.Banner(style.Warning, kit.T("This pet's sprite sheet cannot be read."))
	}
	return component.Row(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 2})},
		component.List(component.ListProps[pet.State]{
			Collection: component.Collection[pet.State]{
				Props: component.Props{Label: kit.T("Moves"), Style: style.Style{Width: 22, FlexShrink: style.Off}},
				Items: all, ItemKey: func(s pet.State) string { return string(s) }, ItemText: moveLabel, Selected: selected,
			},
		}),
		frames[shown%len(frames)],
	)
})

// framesOf returns a move's pictures, all cropped to the cell area that the sheet's moves use. If the sheet does not have the move, it
// returns the resting move's pictures.
func framesOf(props movesProps, move pet.State) []element.Node {
	if props.sheet == nil {
		return nil
	}
	frames := props.sheet.Frames(move)
	if len(frames) == 0 {
		frames = props.sheet.Frames(pet.Idle)
	}
	box := props.sheet.Bounds()
	out := make([]element.Node, len(frames))
	for i, frame := range frames {
		out[i] = component.Image(component.ImageProps{
			Props:  component.Props{Key: "frame", Label: props.title + ": " + moveLabel(move), Style: kit.Fill},
			Source: frame.SubImage(box),
		})
	}
	return out
}

// moveLabel returns a move's label.
func moveLabel(s pet.State) string {
	switch s {
	case pet.Idle:
		return kit.T("Resting")
	case pet.Wave:
		return kit.T("Waving")
	case pet.Run:
		return kit.T("Working")
	case pet.Failed:
		return kit.T("Sad")
	case pet.Review:
		return kit.T("Reviewing")
	case pet.Jump:
		return kit.T("Jumping")
	case pet.Waiting:
		return kit.T("Waiting")
	case pet.Asleep:
		return kit.T("Asleep")
	case pet.Look:
		return kit.T("Looking around")
	}
	return kit.Humanize(string(s))
}
