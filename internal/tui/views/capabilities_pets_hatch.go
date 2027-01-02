package views

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet/hatch"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// Most first looks the server draws for one hatch.
const petMostLooks = 4

type petPicture struct {
	Label  string
	Source image.Image
}

func decodePetPicture(label string, data []byte) *petPicture {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return &petPicture{Label: label, Source: img}
}

func petImage(label string, pic *petPicture, rows int) element.Node {
	return component.Image(component.ImageProps{
		Props:  component.Props{Label: label, Height: style.Cells(rows), FlexShrink: style.Off},
		Source: pic.Source,
	})
}

type petHatchForm struct {
	Concept string
	Title   string
	Style   string
	Looks   int
	Looking string
}

func (f petHatchForm) looking() *bool {
	if f.Looking == "" {
		return nil
	}
	on := f.Looking == "on"
	return &on
}

func petHatchState(it *petv1.Hatching) string {
	switch it.GetState() {
	case "drawing":
		return "drawing looks"
	case "picking":
		return "pick a look"
	case "hatching":
		return "drawing animations"
	case "ready":
		return "ready to keep"
	default:
		return it.GetState()
	}
}

// renderPetHatchTab renders the new pet form and the hatches of the profile.
func renderPetHatchTab(
	t style.Theme,
	p petsDialogProps,
	data petsData,
	form petHatchForm,
	setForm func(petHatchForm),
	updateData func(func(*petsData)),
	openHatch func(string),
	notice func(string),
) []element.Node {
	var out []element.Node
	if data.Err != "" {
		out = append(out, petErrPanel(t, data.Err))
	}
	if !data.Loaded {
		return append(out, kit.LoadingRow(t, "Loading hatches..."))
	}

	active := false
	var rows []element.Node
	for _, h := range data.Hatches {
		it := h
		if !it.GetEnded() {
			active = true
		}
		dot := t.FGDisabled
		var acts []element.Node
		switch it.GetState() {
		case "drawing", "hatching":
			dot = t.Primary
		case "picking", "ready", "stopped":
			dot = t.Warning
		case "failed":
			dot = t.Danger
		case "kept":
			dot = t.Success
		}
		if !it.GetEnded() || it.GetState() == "failed" {
			acts = append(acts, kit.SecondaryBtn("hatch-open-"+it.GetId(), "Open", style.Primary, func() { openHatch(it.GetId()) }))
		}
		desc := it.GetError()
		if desc == "" {
			desc = it.GetStep()
		}
		if desc == "" {
			desc = it.GetConcept()
		}
		if len(rows) > 0 {
			rows = append(rows, kit.Hairline(t, 1))
		}
		rows = append(rows, kit.DotListRow(t, dot, it.GetTitle(), petHatchState(it), desc, acts...))
	}

	if !active {
		svcs := p.Runtime.Services()
		blocked := data.Quote.GetProblem() != ""
		start := func() {
			concept := strings.TrimSpace(form.Concept)
			if concept == "" || blocked || data.Busy != "" || svcs == nil || svcs.Pet == nil {
				return
			}
			updateData(func(d *petsData) { d.Busy, d.Err = "hatch", "" })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
				defer cancel()
				resp, err := svcs.Pet.Hatch(bg, &petv1.HatchRequest{
					Concept:   concept,
					Title:     strings.TrimSpace(form.Title),
					Style:     form.Style,
					Looks:     int32(form.Looks),
					Looking:   form.looking(),
					RequestId: rand.Text(),
				})
				updateData(func(d *petsData) {
					d.Busy = ""
					if err != nil {
						d.Err = rt.DescribeError(err).Message
					}
				})
				if err != nil {
					return
				}
				notice("Hatching " + resp.GetHatch().GetTitle())
				setForm(petHatchForm{})
				openHatch(resp.GetHatch().GetId())
			}()
		}

		styles := []component.Choice[string]{{Item: component.Item{Label: "Default"}}}
		for _, s := range hatch.Styles {
			styles = append(styles, component.Choice[string]{Item: component.Item{Label: s}, Value: s})
		}
		looks := []component.Choice[int]{{Item: component.Item{Label: "Default"}}}
		for n := 1; n <= petMostLooks; n++ {
			looks = append(looks, component.Choice[int]{Item: component.Item{Label: fmt.Sprintf("%d", n)}, Value: n})
		}
		col := component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}
		field := func(id string) component.Props {
			return component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, Disabled: data.Busy != ""}
		}
		out = append(out,
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Box(component.Props{FlexGrow: 2, FlexBasis: style.Zero, MinWidth: style.Zero},
					component.Col(component.Props{Width: style.Full, Gap: 0},
						component.Text("Description", style.Style{FG: t.FGSecondary}),
						kit.AutoTextArea(kit.AutoTextAreaProps{
							ID: "hatch-concept",
							Value: state.Bind(form.Concept, func(v string) {
								form.Concept = v
								setForm(form)
							}),
							Placeholder:   "A sleepy fox in a scarf",
							MinRows:       1,
							MaxRows:       4,
							SubmitOnEnter: true,
							AutoFocus:     true,
							Disabled:      data.Busy != "",
							InModal:       true,
							OnSubmit:      func(string) { start() },
						}),
					),
				),
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					petInput(t, "hatch-title", "Name (optional)", "Automatic", form.Title, false, data.Busy != "", func(v string) {
						form.Title = v
						setForm(form)
					}, start),
				),
			),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(col,
					component.Text("Art style", style.Style{FG: t.FGSecondary}),
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{Props: field("hatch-style"), Value: state.Bind(form.Style, func(v string) {
							form.Style = v
							setForm(form)
						})},
						Choices: component.Choices[string]{Options: styles},
					}),
				),
				component.Col(col,
					component.Text("Concepts", style.Style{FG: t.FGSecondary}),
					component.Select(component.SelectProps[int]{
						Field: component.Field[int]{Props: field("hatch-looks"), Value: state.Bind(form.Looks, func(v int) {
							form.Looks = v
							setForm(form)
						})},
						Choices: component.Choices[int]{Options: looks},
					}),
				),
				component.Col(col,
					component.Text("Gaze poses", style.Style{FG: t.FGSecondary}),
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{Props: field("hatch-looking"), Value: state.Bind(form.Looking, func(v string) {
							form.Looking = v
							setForm(form)
						})},
						Choices: component.Choices[string]{Options: []component.Choice[string]{
							{Item: component.Item{Label: "Default"}},
							{Item: component.Item{Label: "On"}, Value: "on"},
							{Item: component.Item{Label: "Off"}, Value: "off"},
						}},
					}),
				),
			),
		)

		switch q := data.Quote; {
		case data.QuoteErr != "":
			out = append(out, petErrPanel(t, data.QuoteErr))
		case q == nil:
			out = append(out, kit.LoadingRow(t, "Loading cost estimate..."))
		case blocked:
			out = append(out, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(q.GetProblem(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		default:
			service := q.GetTitle()
			if service == "" {
				service = q.GetService()
			}
			if q.GetModel() != "" {
				service += " · " + q.GetModel()
			}
			images := kit.Plural(int(q.GetMost()), "image", "images")
			if q.GetLeast() != q.GetMost() {
				images = fmt.Sprintf("%d to %s", q.GetLeast(), kit.Plural(int(q.GetMost()), "image", "images"))
			}
			if q.GetPrice() != "" {
				images += " · " + q.GetPrice() + " each"
			}
			lbl := "Hatch"
			if data.Busy == "hatch" {
				lbl = "Starting..."
			}
			out = append(out, kit.ListRow(t, service, "", images, kit.PrimaryBtn("hatch-start", lbl, style.Primary, start)))
		}
	}

	if len(rows) > 0 {
		if !active {
			out = append(out, kit.Hairline(t, 1))
		}
		out = append(out, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...))
	}
	return out
}

type petHatchSnapshot struct {
	Rev    uint64
	Hatch  *petv1.Hatching
	Busy   bool
	Err    string
	Looks  map[int32]*petPicture
	Frames []*petPicture
}

type petHatchDialogProps struct {
	Runtime  *rt.Runtime
	ID       string
	OnClose  func()
	OnNotice func(string)
}

// petHatchDialog follows one hatch and offers the actions its state allows.
var petHatchDialog = component.New(func(c *state.Ctx, p petHatchDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(petHatchSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	followSeq, setFollowSeq := state.UseState(c, 0)
	title, setTitle := state.UseState(c, "")
	confirmDiscard, setConfirmDiscard := state.UseState(c, false)

	update := func(fn func(*petHatchSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	it := snap.Hatch
	st := it.GetState()

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			update(func(s *petHatchSnapshot) { s.Err = "Disconnected from server" })
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		f := cli.FollowHatch(ctx, &petv1.HatchIdRequest{Id: p.ID}, func(h *petv1.Hatching) {
			update(func(s *petHatchSnapshot) { s.Hatch = h })
		}, icebath.FollowOptions{})
		go func() {
			<-f.Done()
			if ctx.Err() != nil {
				return
			}
			if f.Gone() {
				update(func(s *petHatchSnapshot) { s.Err = "This hatch no longer exists" })
			} else if err := f.Err(); err != nil {
				update(func(s *petHatchSnapshot) { s.Err = rt.DescribeError(err).Message })
			}
		}()
		return func() {
			cancel()
			f.Stop()
		}
	}, state.On(p.Runtime, p.ID, followSeq))

	drawn := fmt.Sprint(it.GetDrawn())
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Pet == nil || it == nil || it.GetEnded() && st != "failed" {
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
		go func() {
			defer cancel()
			if st == "ready" {
				resp, err := svcs.Pet.Look(ctx, &petv1.LookRequest{Id: p.ID, Sheet: true})
				if err == nil {
					var sheet *pet.Sheet
					if sheet, err = pet.Decode(resp.GetData()); err == nil {
						frames := petSheetFrames(sheet)
						update(func(s *petHatchSnapshot) { s.Frames = frames })
					}
				}
				if err != nil && ctx.Err() == nil {
					update(func(s *petHatchSnapshot) { s.Err = rt.DescribeError(err).Message })
				}
				return
			}
			for _, n := range it.GetDrawn() {
				if storeRef.Current.Get().Looks[n] != nil {
					continue
				}
				resp, err := svcs.Pet.Look(ctx, &petv1.LookRequest{Id: p.ID, Look: n, Crop: true})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					update(func(s *petHatchSnapshot) { s.Err = rt.DescribeError(err).Message })
					continue
				}
				pic := decodePetPicture("", resp.GetData())
				if pic == nil {
					continue
				}
				update(func(s *petHatchSnapshot) {
					looks := map[int32]*petPicture{n: pic}
					for k, v := range s.Looks {
						looks[k] = v
					}
					s.Looks = looks
				})
			}
		}()
		return cancel
	}, state.On(p.ID, drawn, st))

	run := func(call func(context.Context) (*petv1.Hatching, error), done func(*petv1.Hatching)) {
		if svcs == nil || svcs.Pet == nil || snap.Busy {
			return
		}
		ended := it.GetEnded()
		update(func(s *petHatchSnapshot) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			next, err := call(bg)
			if err == nil && next == nil {
				err = errors.New("Server returned an empty hatch response.")
			}
			update(func(s *petHatchSnapshot) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else if ended {
					s.Hatch = next
				}
			})
			if err != nil {
				return
			}
			// The follow stops when a hatch ends, so a resumed one needs a new follow.
			if ended {
				setFollowSeq(followSeq + 1)
			}
			if done != nil {
				done(next)
			}
		}()
	}
	closeWith := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
		p.OnClose()
	}
	keep := func() {
		run(func(bg context.Context) (*petv1.Hatching, error) {
			resp, err := svcs.Pet.Keep(bg, &petv1.KeepRequest{Id: p.ID, Title: strings.TrimSpace(title), RequestId: rand.Text()})
			return resp.GetHatch(), err
		}, func(h *petv1.Hatching) { closeWith("Installed " + h.GetTitle()) })
	}

	var body, actions []element.Node
	discard := kit.SecondaryBtn("hatch-discard", "Discard", style.Danger, func() { setConfirmDiscard(true) })
	switch st {
	case "":
		if snap.Err == "" {
			body = append(body, kit.LoadingRow(t, "Loading hatch..."))
		}
	case "drawing", "hatching":
		body = append(body, component.Progress(component.ProgressProps{
			Props: component.Props{Width: style.Full, Label: fmt.Sprintf("%d / %d", it.GetPhaseDone(), it.GetPhaseTotal())},
			Value: float64(it.GetPhaseDone()),
			Max:   float64(max(it.GetPhaseTotal(), 1)),
		}))
		if it.GetStep() != "" {
			body = append(body, component.Text(it.GetStep(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		actions = append(actions, kit.SecondaryBtn("hatch-discard", "Stop", style.Danger, func() { setConfirmDiscard(true) }))
	case "picking":
		if it.GetStep() != "" {
			body = append(body, component.Text(it.GetStep(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		actions = append(actions, discard, kit.SecondaryBtn("hatch-another", "Draw another", style.ToneAuto, func() {
			run(func(bg context.Context) (*petv1.Hatching, error) {
				resp, err := svcs.Pet.Another(bg, &petv1.HatchRunRequest{Id: p.ID, RequestId: rand.Text()})
				return resp.GetHatch(), err
			}, nil)
		}))
	case "ready":
		if len(snap.Frames) > 0 {
			body = append(body, petGallery(t, snap.Frames))
		}
		body = append(body, petInput(t, "hatch-keep-title", "Name", it.GetTitle(), title, true, snap.Busy, setTitle, keep))
		actions = append(actions, discard, kit.PrimaryBtn("hatch-keep", "Keep", style.Primary, keep))
	case "stopped", "failed":
		if msg := it.GetError(); msg != "" {
			body = append(body, petErrPanel(t, msg))
		} else if it.GetStep() != "" {
			body = append(body, component.Text(it.GetStep(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		actions = append(actions, discard, kit.PrimaryBtn("hatch-resume", "Resume", style.Primary, func() {
			run(func(bg context.Context) (*petv1.Hatching, error) {
				resp, err := svcs.Pet.Resume(bg, &petv1.HatchRunRequest{Id: p.ID, RequestId: rand.Text()})
				return resp.GetHatch(), err
			}, nil)
		}))
	default:
		body = append(body, component.Text(it.GetSummary(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}

	if st != "ready" && len(it.GetDrawn()) > 0 && len(snap.Looks) > 0 {
		var cells []element.Node
		for _, n := range it.GetDrawn() {
			look := n
			pic := snap.Looks[look]
			if pic == nil {
				continue
			}
			label := fmt.Sprintf("Look %d", look+1)
			nodes := []element.Node{petImage(label, pic, 8)}
			switch {
			case st == "picking":
				nodes = append(nodes, kit.SecondaryBtn(fmt.Sprintf("hatch-pick-%d", look), "Pick "+strings.ToLower(label), style.Primary, func() {
					run(func(bg context.Context) (*petv1.Hatching, error) {
						resp, err := svcs.Pet.Pick(bg, &petv1.PickRequest{Id: p.ID, Look: look, RequestId: rand.Text()})
						return resp.GetHatch(), err
					}, nil)
				}))
			case it.GetPicked() == look:
				nodes = append(nodes, kit.StatusDot(t.Success, t.FG, label+" picked"))
			default:
				nodes = append(nodes, component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}))
			}
			cells = append(cells, component.Col(component.Props{AlignItems: style.Center, Gap: 0, FlexShrink: style.Off}, nodes...))
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, AlignItems: style.End, FlexShrink: style.Off}, cells...))
	}
	for _, w := range it.GetWarnings() {
		body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, w))
	}
	if it != nil {
		meta := []string{it.GetService()}
		if it.GetModel() != "" {
			meta = append(meta, it.GetModel())
		}
		drawnLbl := kit.Plural(int(it.GetImages()), "image", "images") + " drawn"
		meta = append(meta, drawnLbl)
		if it.GetPrice() != "" {
			meta = append(meta, it.GetPrice()+" each")
		}
		body = append(body, component.Text(strings.TrimPrefix(strings.Join(meta, " · "), " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Working..."))
	}
	if snap.Err != "" {
		body = append(body, petErrPanel(t, snap.Err))
	}

	dlgTitle := "Hatch"
	if it.GetTitle() != "" {
		dlgTitle = it.GetTitle() + " · " + petHatchState(it)
	}
	mainDlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "hatch-dialog",
		Title:    dlgTitle,
		Subtitle: it.GetConcept(),
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if confirmDiscard {
		stopping := st == "drawing" || st == "hatching"
		dlgTitle, msg, lbl := "Discard "+it.GetTitle()+"?", "This permanently deletes the images drawn for this pet.", "Discard"
		if stopping {
			dlgTitle, msg, lbl = "Stop hatching "+it.GetTitle()+"?", "This stops the hatch and permanently deletes the images drawn so far.", "Stop"
		}
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "hatch-discard-confirm",
			Title:        dlgTitle,
			Message:      msg,
			ConfirmLabel: lbl,
			OnCancel:     func() { setConfirmDiscard(false) },
			OnConfirm: func() {
				setConfirmDiscard(false)
				run(func(bg context.Context) (*petv1.Hatching, error) {
					resp, err := svcs.Pet.Discard(bg, &petv1.HatchIdRequest{Id: p.ID})
					return resp.GetHatch(), err
				}, func(h *petv1.Hatching) {
					verb := "Discarded "
					if stopping {
						verb = "Stopped "
					}
					closeWith(verb + h.GetTitle())
				})
			},
		})
	}
	return component.Col(component.Props{}, mainDlg, confirmNode)
})

// petSheetFrames returns one frame of four animations for a preview.
func petSheetFrames(sheet *pet.Sheet) []*petPicture {
	var out []*petPicture
	box := sheet.Bounds()
	for _, s := range []pet.State{pet.Idle, pet.Wave, pet.Run, pet.Jump} {
		frames := sheet.Frames(s)
		if len(frames) == 0 {
			continue
		}
		img := frames[len(frames)/2]
		out = append(out, &petPicture{Label: string(s), Source: img.SubImage(box.Add(img.Rect.Min))})
	}
	return out
}

func petGallery(t style.Theme, pics []*petPicture) element.Node {
	var cells []element.Node
	for _, pic := range pics {
		cells = append(cells, component.Col(component.Props{AlignItems: style.Center, Gap: 0, FlexShrink: style.Off},
			petImage(pic.Label, pic, 7),
			component.Text(pic.Label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
		))
	}
	return component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, FlexShrink: style.Off}, cells...)
}
