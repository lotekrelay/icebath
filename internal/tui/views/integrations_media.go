package views

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"io"
	"path"
	"strings"
	"time"

	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pictures"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// maxModelRows bounds the rows a model list dialog renders before asking for a filter.
const maxModelRows = 40

// mediaGen is the running or last finished GenerateService.Generate call.
type mediaGen struct {
	Started time.Time
	Busy    bool
	Err     string
	Resp    *generatev1.GenerateResponse
	Image   image.Image
}

// recentImage is one image an image_generate call saved in a session.
type recentImage struct {
	Session string
	Path    string
	Prompt  string
	Title   string
	Time    time.Time
}

// loadRecentImages reads the images saved by the latest image_generate results.
func loadRecentImages(ctx context.Context, svcs *rt.Services, limit int) []recentImage {
	return intgLoadRecentMedia(ctx, svcs, "image_generate", limit)
}

// intgLoadRecentVideos reads the videos saved by the latest video_generate results.
func intgLoadRecentVideos(ctx context.Context, svcs *rt.Services, limit int) []recentImage {
	return intgLoadRecentMedia(ctx, svcs, "video_generate", limit)
}

func intgLoadRecentMedia(ctx context.Context, svcs *rt.Services, toolName string, limit int) []recentImage {
	if svcs.Sessions == nil {
		return nil
	}
	found, err := svcs.Sessions.Search(ctx, &sessionsv1.SearchRequest{Query: toolName, Roles: []string{"tool"}, Sort: "newest", Limit: int32(limit)})
	if err != nil {
		return nil
	}
	var out []recentImage
	for _, hit := range found.GetHits() {
		if hit.GetToolName() != toolName {
			continue
		}
		msg, err := svcs.Sessions.Expand(ctx, &sessionsv1.ExpandRequest{Id: hit.GetSessionId(), Message: hit.GetId(), Lineage: true})
		if err != nil {
			continue
		}
		res := msg.GetMessage().GetResult()
		prompt := res.GetData().GetStructValue().GetFields()["prompt"].GetStringValue()
		seen := map[string]bool{}
		for _, f := range res.GetSaved() {
			if seen[f.GetPath()] || len(out) >= limit {
				continue
			}
			seen[f.GetPath()] = true
			out = append(out, recentImage{Session: hit.GetSessionId(), Path: f.GetPath(), Prompt: prompt, Title: hit.GetTitle(), Time: hit.GetTime().AsTime()})
		}
	}
	return out
}

// loadImagePreview collects a GenerateService.Preview stream into an image and a short description of the source file.
func loadImagePreview(ctx context.Context, svcs *rt.Services, session, file string) (image.Image, string, error) {
	stream, err := svcs.Generate.Preview(ctx, &generatev1.PreviewRequest{SessionId: session, Path: file, Width: 1024, Height: 1024})
	if err != nil {
		return nil, "", err
	}
	defer stream.Close()
	var buf bytes.Buffer
	meta := ""
	for {
		part, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if part.GetExpired() != "" {
			return nil, "", errors.New(part.GetExpired())
		}
		if part.GetSourceWidth() > 0 {
			meta = fmt.Sprintf("%d×%d · %s", part.GetSourceWidth(), part.GetSourceHeight(), part.GetSourceType())
		}
		buf.Write(part.GetData())
		if part.GetDone() {
			break
		}
	}
	img, err := pictures.Decode(buf.Bytes(), 0, 0)
	if err != nil {
		return nil, "", err
	}
	return img, meta, nil
}

// decodeDataURL decodes the base64 data URL GenerateService.Generate returns.
func decodeDataURL(raw string) (image.Image, error) {
	_, data, ok := strings.Cut(raw, ";base64,")
	if !ok {
		return nil, errors.New("The image data could not be read.")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	return pictures.Decode(b, 1024, 1024)
}

// imageCells renders img at the largest cell size that fits maxW columns and the viewport height.
func imageCells(img image.Image, label string, vp style.Size, maxW, chromeRows int) element.Node {
	room := style.Size{W: max(16, min(maxW, vp.W-10)), H: max(8, vp.H-chromeRows)}
	size := graphics.CellSize(img.Bounds().Size(), image.Pt(10, 20), room)
	return component.Box(component.Props{Padding: style.Edges{Bottom: 1}, FlexShrink: style.Off},
		component.Image(component.ImageProps{
			Props:  component.Props{Label: label, Width: style.Cells(size.W), Height: style.Cells(size.H), FlexShrink: style.Off},
			Source: img,
		}),
	)
}

type mediaModelsProps struct {
	Runtime  *rt.Runtime
	Kind     generatev1.Kind
	Service  *generatev1.Service
	OnNotice func(string)
	OnSaved  func()
	OnClose  func()
}

// mediaModelsDialog lists the models of one generation service and sets the one it uses.
var mediaModelsDialog = component.New(func(c *state.Ctx, p mediaModelsProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*generatev1.ModelsResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	current, setCurrent := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")
	modelID, setModelID := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Generate == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			if cli := p.Runtime.Client(); cli != nil && p.Service.GetModelSetting() != "" {
				if val, found, err := cli.SettingText(bg, p.Service.GetModelSetting(), ""); err == nil && found {
					setCurrent(strings.TrimSpace(val))
				}
			}
			got, err := svcs.Generate.Models(bg, &generatev1.ModelsRequest{Kind: p.Kind, Service: p.Service.GetName()})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Kind, p.Service.GetName()))

	choose := func(id string) {
		if busy || svcs == nil || svcs.Generate == nil {
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			res, err := svcs.Generate.Model(bg, &generatev1.ModelRequest{Kind: p.Kind, Service: p.Service.GetName(), Model: id})
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setCurrent(id)
			if p.OnNotice != nil && res.GetNote() != "" {
				p.OnNotice(res.GetNote())
			}
			if p.OnSaved != nil {
				p.OnSaved()
			}
		}()
	}

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	switch {
	case resp == nil && errText == "":
		body = append(body, kit.LoadingRow(t, "Loading models..."))
	case resp != nil && len(resp.GetModels()) == 0:
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Model ID", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "gen-model-id", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(modelID, setModelID),
					},
					Placeholder: current,
					OnSubmit: func(v string) {
						if v = strings.TrimSpace(v); v != "" {
							choose(v)
						}
					},
				},
			}),
		))
	case resp != nil:
		if len(resp.GetModels()) > 8 {
			body = append(body,
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "gen-model-filter", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(filter, setFilter),
						},
						Placeholder: "Filter models",
					},
					Prefix: "⌕ ",
				}),
				kit.Hairline(t, 1),
			)
		}
		inUse := current
		if inUse == "" {
			inUse = resp.GetDefault()
		}
		q := strings.ToLower(strings.TrimSpace(filter))
		var rows []element.Node
		matched := 0
		shownCount := 0
		for _, mItem := range resp.GetModels() {
			m := mItem
			if q != "" && !strings.Contains(strings.ToLower(m.GetId()+" "+m.GetTitle()), q) {
				continue
			}
			matched++
			if shownCount >= maxModelRows {
				continue
			}
			if shownCount > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			shownCount++
			title := m.GetTitle()
			var meta []string
			if title == "" {
				title = m.GetId()
			} else if title != m.GetId() {
				meta = append(meta, m.GetId())
			}
			if m.GetSpeed() != "" {
				meta = append(meta, m.GetSpeed())
			}
			if m.GetPrice() != "" {
				meta = append(meta, m.GetPrice())
			}
			if m.GetMaxDuration() > 0 {
				meta = append(meta, fmt.Sprintf("%d-%ds", m.GetMinDuration(), m.GetMaxDuration()))
			}
			dot := t.FGDisabled
			var right []element.Node
			if strings.EqualFold(m.GetId(), inUse) {
				dot = t.Success
			} else {
				right = append(right, kit.SecondaryBtn("gen-model-use-"+m.GetId(), "Use", style.ToneAuto, func() { choose(m.GetId()) }))
			}
			rows = append(rows, kit.DotListRow(t, dot, title, strings.Join(meta, " · "), m.GetStrengths(), right...))
		}
		if shownCount == 0 {
			body = append(body, component.Text("No matching models", style.Style{FG: t.FGSecondary}))
		} else {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...))
		}
		if matched > shownCount {
			body = append(body, component.Text(fmt.Sprintf("%d more, use the filter to narrow the list", matched-shownCount), style.Style{FG: t.FGSecondary}))
		}
	}

	var actions []element.Node
	if current != "" {
		actions = append(actions, kit.SecondaryBtn("gen-model-default", "Use default", style.ToneAuto, func() { choose("") }))
	}
	if resp != nil && len(resp.GetModels()) == 0 {
		actions = append(actions, kit.PrimaryBtn("gen-model-save", "Save", style.Primary, func() {
			if v := strings.TrimSpace(modelID); v != "" {
				choose(v)
			}
		}))
	} else {
		actions = append(actions, kit.PrimaryBtn("gen-model-done", "Done", style.Primary, p.OnClose))
	}
	sub := ""
	if current != "" {
		sub = "In use: " + current
	} else if resp.GetDefault() != "" {
		sub = "Default: " + resp.GetDefault()
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "gen-models-modal",
		Title:    p.Service.GetTitle() + " models",
		Subtitle: sub,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, body...)
})

type imageGenerateProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Gen        *mediaGen
	OnGenerate func(prompt, aspect, model string)
	OnReset    func()
	OnNotice   func(string)
	OnClose    func()
}

// imageGenerateDialog takes a prompt, then shows the progress and result of GenerateService.Generate.
var imageGenerateDialog = component.New(func(c *state.Ctx, p imageGenerateProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	prompt, setPrompt := state.UseState(c, "")
	aspect, setAspect := state.UseState(c, "square")
	model, setModel := state.UseState(c, "")
	models, setModels := state.UseState[[]*generatev1.Model](c, nil)
	_, setNow := state.UseState(c, time.Time{})

	busy := p.Gen != nil && p.Gen.Busy
	tick := time.Duration(0)
	if busy {
		tick = time.Second
	}
	state.UseInterval(c, tick, func() { setNow(time.Now()) })

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Generate == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			if got, err := svcs.Generate.Models(bg, &generatev1.ModelsRequest{Kind: generatev1.Kind_KIND_IMAGE}); err == nil {
				setModels(got.GetModels())
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime))

	submit := func() {
		if busy || strings.TrimSpace(prompt) == "" {
			return
		}
		p.OnGenerate(strings.TrimSpace(prompt), aspect, model)
	}

	var body, actions []element.Node
	sub := ""
	switch {
	case busy:
		body = append(body, kit.LoadingRow(t, fmt.Sprintf("Generating image... %ds", int(time.Since(p.Gen.Started).Seconds()))))
		actions = append(actions, kit.SecondaryBtn("gen-img-hide", "Close", style.ToneAuto, p.OnClose))
	case p.Gen != nil && p.Gen.Resp.GetSuccess():
		resp := p.Gen.Resp
		sub = resp.GetProvider()
		if resp.GetModel() != "" {
			sub += " · " + resp.GetModel()
		}
		if p.Gen.Image != nil {
			body = append(body, imageCells(p.Gen.Image, "Generated image", p.Viewport, 72, 17))
		}
		if ref := resp.GetImage(); ref != "" && !strings.HasPrefix(strings.ToLower(ref), "data:") {
			body = append(body, component.Text(ref, style.Style{FG: t.FGSecondary, TextWrap: style.WrapChar}))
			actions = append(actions, kit.SecondaryBtn("gen-img-copy", "Copy path", style.ToneAuto, func() {
				intgCopyNotice(curApp, ref, "Image path copied", p.OnNotice)
			}))
		}
		if p.Gen.Err != "" {
			body = append(body, component.Text(p.Gen.Err, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		actions = append(actions,
			kit.SecondaryBtn("gen-img-new", "New image", style.ToneAuto, p.OnReset),
			kit.PrimaryBtn("gen-img-done", "Done", style.Primary, p.OnClose),
		)
	default:
		if p.Gen != nil && p.Gen.Err != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(p.Gen.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Prompt", style.Style{FG: t.FGSecondary}),
				component.TextArea(component.TextAreaProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "gen-img-prompt", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(prompt, setPrompt),
						},
						Placeholder: "Describe the image",
						OnSubmit:    func(string) { submit() },
					},
					Rows:    3,
					MaxRows: 6,
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Aspect ratio", style.Style{FG: t.FGSecondary}),
				kit.SegmentedBar("gen-img-aspect", []kit.SegmentOption{
					{ID: "gen-img-square", Label: "Square", Value: "square"},
					{ID: "gen-img-landscape", Label: "Landscape", Value: "landscape"},
					{ID: "gen-img-portrait", Label: "Portrait", Value: "portrait"},
				}, aspect, setAspect),
			),
		)
		if len(models) > 0 {
			opts := []component.Choice[string]{{Item: component.Item{ID: "default", Label: "Configured model"}, Value: ""}}
			for _, m := range models {
				lbl := m.GetTitle()
				if lbl == "" {
					lbl = m.GetId()
				}
				opts = append(opts, component.Choice[string]{Item: component.Item{ID: m.GetId(), Label: lbl}, Value: m.GetId()})
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Model", style.Style{FG: t.FGSecondary}),
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "gen-img-model", Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(model, setModel),
					},
					Choices: component.Choices[string]{Options: opts},
				}),
			))
		}
		actions = append(actions,
			kit.SecondaryBtn("gen-img-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("gen-img-submit", "Generate", style.Primary, submit),
		)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "gen-img-modal",
		Title:    "Generate image",
		Subtitle: sub,
		MaxWidth: 78,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, body...)
})

type imagePreviewProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Item     recentImage
	OnNotice func(string)
	OnClose  func()
}

// imagePreviewDialog shows one saved image of a session through GenerateService.Preview.
var imagePreviewDialog = component.New(func(c *state.Ctx, p imagePreviewProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	img, setImg := state.UseState[image.Image](c, nil)
	meta, setMeta := state.UseState(c, "")
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Generate == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			got, about, err := loadImagePreview(bg, svcs, p.Item.Session, p.Item.Path)
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setMeta(about)
			setImg(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Item.Session, p.Item.Path))

	title := p.Item.Prompt
	if title == "" {
		title = path.Base(p.Item.Path)
	}
	var body []element.Node
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case img == nil:
		body = append(body, kit.LoadingRow(t, "Loading image..."))
	default:
		body = append(body, imageCells(img, title, p.Viewport, 72, 17))
	}
	body = append(body, component.Text(p.Item.Path, style.Style{FG: t.FGSecondary, TextWrap: style.WrapChar}))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "gen-preview-modal",
		Title:    title,
		Subtitle: meta,
		MaxWidth: 78,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("gen-preview-copy", "Copy path", style.ToneAuto, func() {
				intgCopyNotice(curApp, p.Item.Path, "Image path copied", p.OnNotice)
			}),
			kit.PrimaryBtn("gen-preview-done", "Done", style.Primary, p.OnClose),
		},
	}, body...)
})
