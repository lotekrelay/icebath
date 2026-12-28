package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// studio is the user's input for making an image, and the latest image.
type studio struct {
	prompt string
	aspect string
	model  string // Model for this image only. Empty means the model from the settings.
	busy   bool
	made   *generatev1.GenerateResponse
	data   []byte // The latest image's file contents
	failed string
}

// mostImage is the maximum size, in bytes, for an image in the server's answer. The server does not let a client request more.
const mostImage = 16_000_000

type makeProps struct {
	media
	made *state.Store[studio]
}

// makeTab makes an image from a description with the service in use, and shows it.
var makeTab = component.New(func(c *state.Ctx, props makeProps) element.Node {
	m, env := props.media, props.env
	now := state.Use(c, props.made)
	change := func(fn func(*studio)) {
		props.made.Update(func(s studio) studio {
			fn(&s)
			return s
		})
	}
	ready := kit.UseQuery(c, func(ctx context.Context) (*generatev1.GenerateResponse, error) {
		return m.client.Generate(ctx, &generatev1.GenerateRequest{Profile: m.profile, Probe: true})
	}, m.profile, m.set.stamp())
	draw := func() {
		asked := props.made.Get()
		if asked.busy || strings.TrimSpace(asked.prompt) == "" {
			return
		}
		change(func(s *studio) { s.busy, s.failed = true, "" })
		// The image is paid for, so it is finished regardless of what the user does in the meantime.
		go func() {
			answer, err := m.client.Generate(env.Life(), &generatev1.GenerateRequest{
				Profile: m.profile, Prompt: asked.prompt, Aspect: asked.aspect, Model: asked.model, MaxBytes: mostImage, RequestId: uuid.NewString(),
			})
			change(func(s *studio) {
				s.busy = false
				switch {
				case err != nil:
					s.failed = kit.Said(err)
				case !answer.GetSuccess():
					s.failed = kit.Or(answer.GetError(), kit.T("The service did not make an image and did not say why."))
				default:
					s.made, s.data = answer, inline(answer.GetImageData())
				}
			})
			if err == nil && answer.GetSuccess() {
				env.Done(kit.T("The image is ready"))
			}
		}()
	}
	var unready, result element.Node
	if ready.Loaded || ready.Err == nil && !ready.Pending {
		if !ready.Value.GetAvailable() {
			unready = kit.Banner(style.Warning, kit.T("No image service is ready. Set one up under \"Services\" first."))
		}
	}
	switch {
	case now.busy:
		result = kit.Loading(kit.T("The image is being made. This can take a few minutes."))
	case now.failed != "":
		result = kit.Banner(style.Danger, now.failed)
	case now.made != nil:
		result = finished(m, now)
	}
	return column(
		unready,
		component.TextArea(component.TextAreaProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Image description"), AutoFocus: true, Style: style.Style{FlexShrink: style.Off}},
				Value: state.Bind(now.prompt, func(next string) { change(func(s *studio) { s.prompt = next }) }),
			},
			Placeholder: kit.T("A lighthouse in a storm, painted in oil"),
			OnSubmit:    func(string) { draw() },
		}, Rows: 2, MaxRows: 4, SubmitOnEnter: true}),
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Center, FlexWrap: style.On},
			component.RadioGroup(component.RadioGroupProps[string]{
				Field: component.Field[string]{
					Props: component.Props{Style: style.Style{FlexDirection: style.Row, Gap: 2}},
					Value: state.Bind(now.aspect, func(next string) { change(func(s *studio) { s.aspect = next }) }),
				},
				Choices: component.Choices[string]{Options: []component.Choice[string]{
					{Item: component.Item{Label: kit.T("Square")}, Value: "square"},
					{Item: component.Item{Label: kit.T("Landscape")}, Value: "landscape"},
					{Item: component.Item{Label: kit.T("Portrait")}, Value: "portrait"},
				}},
			}),
			kit.Buttons(
				kit.Action{Label: kit.T("Make the image"), Primary: true, Disabled: now.busy || strings.TrimSpace(now.prompt) == "", Do: draw},
				kit.Action{Label: kit.T("Model: %s", kit.Or(now.model, kit.T("from the settings"))), Do: func() { pickModel(m, change) }},
			),
		),
		result,
	)
})

// pickModel lets the user pick the next image's model from the models that the service in use offers.
func pickModel(m media, change func(func(*studio))) {
	m.env.Go(kit.T("Model for this image"), func(ctx context.Context) error {
		listed, err := m.client.Models(ctx, &generatev1.ModelsRequest{Profile: m.profile, Kind: m.kind})
		if err != nil {
			return err
		}
		options := []kit.Choice{{Value: "", Label: kit.T("The model from the settings")}}
		for _, o := range listed.GetModels() {
			options = append(options, kit.Choice{Value: o.GetId(), Label: kit.Or(o.GetTitle(), o.GetId()), Badge: o.GetPrice(), About: o.GetStrengths()})
		}
		m.env.Choose(kit.Choosing{Title: kit.T("Model for this image"), Options: options, Pick: func(_ context.Context, id string) error {
			change(func(s *studio) { s.model = id })
			return nil
		}})
		return nil
	})
}

// finished shows the new image, its location, and the service and the model that made it.
func finished(m media, now studio) element.Node {
	var picture element.Node
	if len(now.data) > 0 {
		picture = kit.Picture(now.data, kit.T("Generated image"), kit.Fill)
	} else {
		picture = kit.Quiet(kit.T("The image is too large to show here, or could not be read."))
	}
	link := strings.HasPrefix(now.made.GetImage(), "https://") || strings.HasPrefix(now.made.GetImage(), "http://")
	where := now.made.GetImage()
	if strings.HasPrefix(where, "data:") {
		where = ""
	}
	return column(
		kit.Facts(
			kit.Fact{Label: kit.T("Made by"), Value: strings.TrimSpace(now.made.GetProvider() + " " + now.made.GetModel())},
			kit.Fact{Label: kit.T("Location"), Value: where},
		),
		kit.Buttons(
			larger(m.env, kit.T("Generated image"), now.data),
			kit.Action{Label: kit.T("Save a copy"), Hidden: len(now.data) == 0, Do: func() { saveCopy(m.env, now.data) }},
			kit.Action{Label: kit.T("Open it in the browser"), Hidden: !link, Do: func() { m.env.OpenLink(now.made.GetImage()) }},
		),
		picture,
	)
}

// inline decodes a data URL. It returns nil if url is anything else.
func inline(url string) []byte {
	head, body, ok := strings.Cut(url, ",")
	if !ok || !strings.HasPrefix(head, "data:") || !strings.HasSuffix(head, ";base64") {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil
	}
	return data
}

// larger is the action that shows a picture on its own page.
func larger(env *kit.Env, title string, data []byte) kit.Action {
	return kit.Action{Label: kit.T("Show larger"), Hidden: len(data) == 0, Do: func() {
		env.Push(title, column(kit.Picture(data, title, kit.Fill)))
	}}
}

// saveCopy asks where to save a picture on this computer and writes it there. It never replaces an existing file.
func saveCopy(env *kit.Env, data []byte) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Save a copy"), Label: kit.T("File on this computer"), Value: "image" + extension(data), Yes: kit.T("Save"),
		Hint: kit.T("A name without a folder is saved in the folder %s.", env.Folder),
		Submit: func(_ context.Context, name string) error {
			path := env.ExpandPath(name)
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if errors.Is(err, os.ErrExist) {
				return errors.New(kit.T("The file %s already exists. Choose another name.", path))
			}
			if err != nil {
				return err
			}
			_, err = f.Write(data)
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Saved"), path)
			return nil
		},
	})
}

// extension returns a picture's file extension, based on its first bytes.
func extension(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return ".jpg"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return ".gif"
	case len(data) > 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp"
	}
	return ".png"
}

type previewProps struct {
	media
	start string // Path to show at first
}

// previewed is the part of a preview that has arrived, with the server's details about it.
type previewed struct {
	head *generatev1.PreviewResponse // The first part, which has the sizes and the types
	data []byte
	done bool
	gone string // Why the picture is not available anymore
}

// previewTab shows a picture that the chat's session can read on the server's computer, in any format that the server supports.
var previewTab = component.New(func(c *state.Ctx, props previewProps) element.Node {
	m, env := props.media, props.env
	session := kit.UseSession(c)
	asked, ask := state.UseState(c, &generatev1.PreviewRequest{Path: props.start})
	shown := kit.UseStream(c, func(ctx context.Context, emit func(*previewed)) error {
		if session.ID == "" || asked.GetPath() == "" {
			return nil
		}
		request := proto.Clone(asked).(*generatev1.PreviewRequest)
		request.Profile, request.SessionId = kit.Or(m.profile, session.Profile), session.ID
		stream, err := m.client.Preview(ctx, request)
		if err != nil {
			return err
		}
		var now previewed
		return kit.Each(stream, func(part *generatev1.PreviewResponse) {
			if now.head == nil {
				now.head = part
			}
			now.data, now.done, now.gone = append(now.data, part.GetData()...), part.GetDone(), part.GetExpired()
			next := now
			emit(&next)
		})
	}, session.ID, asked)
	if session.ID == "" {
		return kit.Empty(kit.T("The chat has no session yet. A preview shows an image that the chat's session can read, so start a session first."))
	}
	choose := func() {
		env.Ask(kit.T("Preview a file"), kit.FormProps{
			Message: asked, Hide: []string{"session_id"}, Yes: kit.T("Show"),
			Labels: map[string]string{"path": kit.T("Image"), "width": kit.T("Largest width"), "height": kit.T("Largest height")},
			Hints: map[string]string{
				"path":  kit.T("A path on the server's computer or in the session's sandbox, or a path relative to the session's folder."),
				"width": kit.T("In pixels. 0 means 2048, and the maximum is 4096."), "height": kit.T("In pixels. 0 means 2048, and the maximum is 4096."),
			},
			OnSubmit: func(_ context.Context, filled proto.Message) error {
				request := filled.(*generatev1.PreviewRequest)
				if strings.TrimSpace(request.GetPath()) == "" {
					return errors.New(kit.T("Enter the image to show."))
				}
				ask(request)
				return nil
			},
		})
	}
	var content element.Node
	switch {
	case asked.GetPath() == "":
		content = kit.Empty(kit.T("Choose an image to preview. The chat's session can read the images that a tool saved or made, and the " +
			"images in the session's folder."))
	case shown.Err != nil:
		content = kit.Failed(shown.Err, shown.Reload)
	case !shown.Loaded:
		content = kit.Loading("")
	default:
		content = preview(shown.Value)
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Preview a file"), Actions: []kit.Action{
		{Label: kit.T("Choose an image"), Key: "c", Primary: true, Do: choose},
		larger(env, asked.GetPath(), complete(shown.Value)),
		{Label: kit.T("Save a copy"), Key: "w", Hidden: len(complete(shown.Value)) == 0,
			Do: func() { saveCopy(env, shown.Value.data) }},
	}}, kit.Quiet(asked.GetPath()), content)
})

// complete returns a preview's picture once all of it has arrived, and nil before that.
func complete(p *previewed) []byte {
	if p == nil || !p.done {
		return nil
	}
	return p.data
}

// preview shows a preview, or its loading progress.
func preview(p *previewed) element.Node {
	if p.gone != "" {
		return kit.Banner(style.Warning, p.gone)
	}
	if !p.done {
		return component.Progress(component.ProgressProps{Props: component.Props{Label: kit.T("The preview is loading")},
			Value: float64(len(p.data)), Max: float64(max(p.head.GetSize(), 1)), ShowPercent: true})
	}
	return column(
		kit.Facts(kit.Fact{Label: kit.T("Image"), Value: kit.T("%s, %d x %d pixels, shown at %d x %d", p.head.GetSourceType(),
			p.head.GetSourceWidth(), p.head.GetSourceHeight(), p.head.GetWidth(), p.head.GetHeight())}),
		kit.Picture(p.data, kit.T("The image"), kit.Fill),
	)
}
