package pets

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// hatchProps are the props for hatchPanel.
type hatchProps struct {
	listed *petv1.Hatching // The hatch from the list
	reload func()          // Reloads the list
}

// hatchPanel follows a hatch and shows its progress, its pictures and the actions available in its current state.
var hatchPanel = component.New(func(c *state.Ctx, props hatchProps) element.Node {
	env := kit.Use(c)
	id := props.listed.GetId()
	// The follower ends with the hatch. When a failed hatch is resumed, a new follower starts.
	followed := kit.UseFollow(c, func(ctx context.Context, each func(*petv1.Hatching)) *icebath.Follower {
		return env.Client.FollowHatch(ctx, &petv1.HatchIdRequest{Id: id}, each, icebath.FollowOptions{}).Follower
	}, id, props.listed.GetEnded())
	styles := useStyles(c)
	// The list is ahead of the follower when a hatch changes after it ends, for example when a failed hatch is discarded.
	h := followed.Value
	if h == nil || props.listed.GetUpdated().AsTime().After(h.GetUpdated().AsTime()) {
		h = props.listed
	}

	var trouble, progress element.Node
	switch {
	case followed.Err != nil:
		trouble = kit.Banner(style.Warning, kit.Said(followed.Err))
	case h.GetState() == "failed" && h.GetError() != "":
		trouble = kit.Banner(style.Danger, h.GetError())
	case len(h.GetWarnings()) > 0:
		trouble = kit.Banner(style.Warning, strings.Join(h.GetWarnings(), "\n"))
	}
	if s := h.GetState(); s == "drawing" || s == "hatching" {
		progress = component.Progress(component.ProgressProps{
			Props: component.Props{Label: stateOf(h).label, FlexShrink: style.Off},
			Value: float64(h.GetPhaseDone()), Max: float64(max(h.GetPhaseTotal(), 1)), ShowPercent: true,
		})
	}
	look := kit.Humanize(h.GetStyle())
	for _, o := range styles {
		if o.GetValue() == h.GetStyle() {
			look = kit.Or(o.GetTitle(), o.GetValue())
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: h.GetTitle(), Actions: hatchActions(env, h, props.reload)},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			kit.Strong(h.GetTitle()), kit.Badge(stateOf(h).label, stateOf(h).tone), kit.Quiet(next(h))),
		progress, trouble,
		hatchPictures(picturesProps{hatch: h, art: look, changed: props.reload}),
	)
})

// next describes a hatch's current step, or the user's next choice.
func next(h *petv1.Hatching) string {
	switch h.GetState() {
	case "drawing", "hatching":
		return h.GetStep()
	case "picking":
		return kit.T("Pick the look to hatch, or draw another look.")
	case "ready":
		return kit.T("Keep the pet to install it, or discard it.")
	case "stopped":
		return kit.T("It stopped when icebath closed. Resume it, or discard it.")
	case "failed":
		return kit.T("Resume it to try again with the pictures already drawn, or discard it.")
	case "kept":
		return kit.T("It is installed under the name %s.", h.GetPet())
	case "cancelled", "discarded":
		return kit.T("Its pictures are deleted.")
	}
	return h.GetStep()
}

// hatchActions returns the actions available in a hatch's current state. They call changed after each change.
func hatchActions(env *kit.Env, h *petv1.Hatching, changed func()) []kit.Action {
	var actions []kit.Action
	discard := kit.Action{
		Label: kit.T("Discard"), Key: "d", Tone: style.Danger,
		Confirm: kit.T("Discard %s? This deletes its pictures.", h.GetTitle()),
		Run: func(ctx context.Context) error {
			_, err := service(env).Discard(ctx, &petv1.HatchIdRequest{Id: h.GetId()})
			if err == nil {
				changed()
			}
			return err
		},
	}
	switch h.GetState() {
	case "drawing", "hatching":
		discard.Label = kit.T("Stop the hatch")
		discard.Confirm = kit.T("Stop hatching %s? This deletes the pictures drawn so far.", h.GetTitle())
		actions = append(actions, discard)
	case "picking":
		for _, look := range h.GetDrawn() {
			actions = append(actions, pickAction(env, h, look, strconv.Itoa(int(look)+1), changed))
		}
		actions = append(actions, kit.Action{Label: kit.T("Draw another look"), Key: "a", Run: func(ctx context.Context) error {
			_, err := service(env).Another(ctx, &petv1.HatchRunRequest{Id: h.GetId(), RequestId: uuid.NewString()})
			if err == nil {
				changed()
			}
			return err
		}}, discard)
	case "ready":
		actions = append(actions, kit.Action{Label: kit.T("Keep"), Key: "k", Primary: true, Tone: style.Success, Do: func() {
			keep(env, h, changed)
		}}, discard)
	case "stopped", "failed":
		actions = append(actions, kit.Action{Label: kit.T("Resume"), Key: "r", Primary: true, Run: func(ctx context.Context) error {
			_, err := service(env).Resume(ctx, &petv1.HatchRunRequest{Id: h.GetId(), RequestId: uuid.NewString()})
			if err == nil {
				changed()
			}
			return err
		}}, discard)
	case "kept":
		actions = append(actions,
			kit.Action{Label: kit.T("Show as a widget"), Key: "w", Do: func() { showWidget(env, h.GetPet()) }},
			kit.Action{Label: kit.T("Show moves"), Key: "m", Do: func() { env.Open("pets", "info "+h.GetPet()) }})
	}
	return append(actions, kit.Action{Label: kit.T("Details"), Key: "i", Do: func() {
		env.Show(h.GetTitle(), kit.Detail(kit.DetailProps{Message: h}))
	}})
}

// pickAction returns the action that hatches one of the looks.
func pickAction(env *kit.Env, h *petv1.Hatching, look int32, key string, changed func()) kit.Action {
	return kit.Action{
		Label: kit.T("Hatch look %d", look+1), Key: key, Primary: true,
		Confirm: kit.T("Hatch look %d? The image service draws all its moves and charges for each picture.", look+1),
		Run: func(ctx context.Context) error {
			_, err := service(env).Pick(ctx, &petv1.PickRequest{Id: h.GetId(), Look: look, RequestId: uuid.NewString()})
			if err == nil {
				changed()
			}
			return err
		},
	}
}

// keep asks for the hatched pet's title and installs the pet.
func keep(env *kit.Env, h *petv1.Hatching, changed func()) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Keep %s", h.GetTitle()), Label: kit.T("Title"), Value: h.GetTitle(), Optional: true, Yes: kit.T("Keep"),
		Hint: kit.T("The pet's title. If you leave it empty, the pet keeps the hatch's title."),
		Submit: func(ctx context.Context, title string) error {
			answer, err := service(env).Keep(ctx, &petv1.KeepRequest{Id: h.GetId(), Title: title, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			tellInstalled(env, answer.GetPet())
			changed()
			return nil
		},
	})
}

// picturesProps are the props for hatchPictures.
type picturesProps struct {
	hatch   *petv1.Hatching
	art     string // The art style's name
	changed func() // Called after a look is picked
}

// hatchPictures shows a hatch's pictures: all looks until the user picks a look, the picked look while the pet hatches, and the pet's
// moves after it has hatched. The looks are followed by the hatch's facts.
func hatchPictures(props picturesProps) element.Node {
	h := props.hatch
	switch h.GetState() {
	case "ready":
		return hatchedSheet(h).Key("sheet")
	case "cancelled", "kept", "discarded":
		return hatchFacts(props)
	}
	looks := h.GetDrawn()
	if h.GetPicked() >= 0 {
		looks = []int32{h.GetPicked()}
	}
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Key: "looks", Style: kit.Fill}},
		component.Col(component.Props{Gap: 1},
			component.Row(component.Props{ColumnGap: 2, RowGap: 1, FlexWrap: style.On},
				element.Each(looks, func(look int32) string { return strconv.Itoa(int(look)) }, func(_ int, look int32) element.Node {
					return lookCard(lookProps{hatch: h, look: look, changed: props.changed})
				})),
			hatchFacts(props),
		))
}

// hatchFacts shows a hatch's request and its progress so far.
func hatchFacts(props picturesProps) element.Node {
	h := props.hatch
	rows := make([]string, len(h.GetRows()))
	for i, row := range h.GetRows() {
		rows[i] = kit.Humanize(row)
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Description"), Value: h.GetConcept()},
		kit.Fact{Label: kit.T("Art style"), Value: props.art},
		kit.Fact{Label: kit.T("Image service"), Value: strings.TrimSpace(h.GetService() + " " + h.GetModel())},
		kit.Fact{Label: kit.T("Price per picture"), Value: h.GetPrice()},
		kit.Fact{Label: kit.T("Pictures drawn"), Value: kit.Number(h.GetImages())},
		kit.Fact{Label: kit.T("Moves drawn"), Value: strings.Join(rows, ", ")},
		kit.Fact{Label: kit.T("Looking poses"), Value: yes(h.GetLooking())},
		kit.Fact{Label: kit.T("Started"), Value: kit.When(h.GetCreated().AsTime().Local())},
	)
}

// lookProps are the props for lookCard and lookPage.
type lookProps struct {
	hatch   *petv1.Hatching
	look    int32  // The look's index, starting at 0
	changed func() // Called after the look is picked
}

// useLook loads one of a hatch's looks, either whole or cropped to its opaque part.
func useLook(c *state.Ctx, props lookProps, crop bool) kit.Query[*petv1.LookResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*petv1.LookResponse, error) {
		return service(env).Look(ctx, &petv1.LookRequest{Id: props.hatch.GetId(), Look: props.look, Crop: crop})
	}, props.hatch.GetId(), props.look, crop)
}

// lookCard shows one of the looks with its number.
var lookCard = component.New(func(c *state.Ctx, props lookProps) element.Node {
	env := kit.Use(c)
	loaded := useLook(c, props, true)
	name := kit.T("Look %d", props.look+1)
	var picture element.Node
	switch {
	case loaded.Loaded:
		picture = kit.Picture(loaded.Value.GetData(), name, style.Style{Width: 22, Height: 10})
	case loaded.Err != nil:
		picture = kit.Toned(kit.Said(loaded.Err), style.Danger)
	default:
		picture = component.Spinner(component.SpinnerProps{Label: kit.T("Loading the picture")})
	}
	return component.Col(component.Props{Width: 22, FlexShrink: style.Off},
		component.Box(component.Props{Height: 10}, picture),
		component.Row(component.Props{Gap: 1},
			kit.Strong(name),
			kit.Buttons(kit.Action{Label: kit.T("Look closer"), Do: func() { env.Push(name, lookPage(props)) }})),
	)
})

// lookPage shows one of the looks at the largest size that fits the page.
var lookPage = component.New(func(c *state.Ctx, props lookProps) element.Node {
	env := kit.Use(c)
	whole, setWhole := state.UseState(c, false)
	loaded := useLook(c, props, !whole)
	crop := kit.Action{Label: kit.T("Show the whole picture"), Key: "c", Do: func() { setWhole(true) }}
	if whole {
		crop = kit.Action{Label: kit.T("Show only the pet"), Key: "c", Do: func() { setWhole(false) }}
	}
	pick := pickAction(env, props.hatch, props.look, "p", func() {
		props.changed()
		env.Back()
	})
	pick.Hidden = props.hatch.GetState() != "picking"
	return kit.Body(kit.BodyProps{Actions: []kit.Action{pick, crop}}, kit.Load(loaded, func(r *petv1.LookResponse) element.Node {
		said := kit.T("%d by %d pixels", r.GetWidth(), r.GetHeight())
		if o := r.GetOpaque(); whole && o != nil {
			said = kit.T("%d by %d pixels, of which the pet fills %d by %d at %d, %d", r.GetWidth(), r.GetHeight(),
				o.GetWidth(), o.GetHeight(), o.GetX(), o.GetY())
		}
		return component.Col(component.Props{Style: kit.Fill},
			kit.Picture(r.GetData(), kit.T("Look %d", props.look+1), kit.Fill), kit.Quiet(said))
	}))
})

// hatchedSheet plays a hatched pet's moves before the pet is installed.
var hatchedSheet = component.New(func(c *state.Ctx, h *petv1.Hatching) element.Node {
	env := kit.Use(c)
	loaded := kit.UseQuery(c, func(ctx context.Context) (*pet.Sheet, error) {
		answer, err := service(env).Look(ctx, &petv1.LookRequest{Id: h.GetId(), Sheet: true})
		if err != nil {
			return nil, err
		}
		// If the sheet cannot be read, moves shows a warning.
		sheet, _ := pet.Decode(answer.GetData())
		return sheet, nil
	}, h.GetId())
	return kit.Load(loaded, func(sheet *pet.Sheet) element.Node {
		return moves(movesProps{sheet: sheet, title: h.GetTitle()})
	})
})
