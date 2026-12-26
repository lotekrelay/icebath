package views

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	generatev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/pictures"
)

// imagesView lists the services that make images for the agent, with the model each service uses.
func imagesView() View {
	return View{
		Target: "images", Also: []string{"imagegen"}, Title: "Image generation", About: "Choose the service that makes images for the agent, and its model",
		Group: GroupModels, Words: "image picture draw generate art illustration",
		Render: func(open Open) m.Node {
			return generatePage(generateProps{open: open, kind: generatev1.Kind_KIND_IMAGE})
		},
	}
}

// videosView lists the services that make videos for the agent, with the model each service uses.
func videosView() View {
	return View{
		Target: "videos", Also: []string{"videogen"}, Title: "Video generation",
		About: "Turn video generation on or off, and choose the service that makes videos for the agent and its model",
		Group: GroupModels, Words: "video clip movie animation generate",
		Render: func(open Open) m.Node {
			return generatePage(generateProps{open: open, kind: generatev1.Kind_KIND_VIDEO})
		},
	}
}

// generateProps configure the view for one kind of generation.
type generateProps struct {
	// open closes the view and gives the argument it opened with
	open Open
	// kind is what the services make
	kind generatev1.Kind
}

// generateModels are the models a generation service offers, with the one it makes with now.
type generateModels struct {
	// service is the service the models belong to
	service string
	// listed are the models, with the default one
	listed *generatev1.ModelsResponse
	// current is the model in the service's setting, empty when the service uses its default
	current string
}

// generateArgument splits what /images or /videos was opened with into the profile it names and the words after it.
func generateArgument(argument string) (string, []string) {
	words := strings.Fields(argument)
	profile := ""
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	return profile, words
}

// generateChoose returns the service the command's words point at: the service after models, a service named alone, or the first
// service with every word in its name, title or description.
func generateChoose(services []*generatev1.Service, words []string) string {
	if len(words) == 0 {
		return ""
	}
	verb := strings.ToLower(words[0])
	switch {
	case verb == "models" && len(words) == 2:
		return words[1]
	case verb == "models", verb == "model", verb == "status", verb == "auto", verb == "on", verb == "off":
		for _, service := range services {
			if service.GetState() == generatev1.State_STATE_IN_USE {
				return service.GetName()
			}
		}
		return ""
	}
	for _, service := range services {
		if strings.EqualFold(service.GetName(), words[0]) && len(words) == 1 {
			return service.GetName()
		}
	}
	for _, service := range services {
		text := strings.ToLower(service.GetName() + " " + service.GetTitle() + " " + service.GetDescription())
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, strings.ToLower(word)) }) {
			return service.GetName()
		}
	}
	return ""
}

// generatePage lists the services for one kind of generation and how ready each is. It chooses the service and its model, sets a
// service up, turns videos on or off, and makes a trial image.
var generatePage = m.Component(func(c *m.Ctx, p generateProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	video := p.kind == generatev1.Kind_KIND_VIDEO
	profile, words := generateArgument(p.open.Argument)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*generatev1.ListResponse, error) {
		return generatev1connect.NewGenerateServiceClient(conn).List(ctx, &generatev1.ListRequest{Profile: profile, Kind: p.kind})
	}, nil, profile)
	chosen, setChosen := m.UseState(c, (*generatev1.Service)(nil))
	selected := chosen
	if name := chosen.GetName(); name != "" {
		for _, svc := range listed.Value.GetServices() {
			if svc.GetName() == name {
				selected = svc
				break
			}
		}
	}
	models := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (generateModels, error) {
		if selected == nil {
			return generateModels{}, nil
		}
		answer, err := generatev1connect.NewGenerateServiceClient(conn).Models(ctx, &generatev1.ModelsRequest{Profile: profile, Kind: p.kind,
			Service: selected.GetName()})
		if err != nil {
			return generateModels{}, err
		}
		current := ""
		if key := selected.GetModelSetting(); key != "" {
			held, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: key, Profile: profile})
			if err == nil {
				current = icebath.ValueText(held.GetSetting().GetValue())
			}
		}
		return generateModels{service: selected.GetName(), listed: answer, current: current}, nil
	}, nil, selected.GetName(), selected.GetState(), selected.GetModelSetting(), profile)

	services := slices.Clone(listed.Value.GetServices())
	slices.SortStableFunc(services, func(a, b *generatev1.Service) int { return cmp.Compare(generateRank(a), generateRank(b)) })
	noun, section := w.T("Image generation"), "image_gen"
	if video {
		noun, section = w.T("Video generation"), "video_gen"
	}
	note := ""
	switch answer := listed.Value; {
	case answer == nil:
	case video && !answer.GetOn():
		note = w.T("off")
	case answer.GetServing() != "":
		note = w.T("made by %s", answer.GetServing())
	case answer.GetHindrance() != "":
		note = kit.OneLine(answer.GetHindrance())
	}
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	automatic := listed.Value.GetChosen() == ""
	actions := []kit.Action{
		{Key: "A", Title: w.T("automatic"), Off: off(automatic, w.T("icebath already uses the first service that is ready.")), Run: func() {
			run.Do(noun, func(ctx context.Context, conn core.Conn) error {
				answer, err := generatev1connect.NewGenerateServiceClient(conn).Choose(ctx, &generatev1.ChooseRequest{Profile: profile, Kind: p.kind})
				generateSaid(app, noun, answer.GetNote())
				return err
			}, listed.Reload)
		}},
	}
	if video {
		turn := w.T("turn on")
		if listed.Value.GetOn() {
			turn = w.T("turn off")
		}
		on := !listed.Value.GetOn()
		actions = append(actions, kit.Action{Key: "space", Title: turn, Run: func() {
			run.Do(noun, func(ctx context.Context, conn core.Conn) error {
				answer, err := generatev1connect.NewGenerateServiceClient(conn).Videos(ctx, &generatev1.VideosRequest{Profile: profile, On: on})
				generateSaid(app, noun, answer.GetNote())
				return err
			}, listed.Reload)
		}})
	}
	actions = append(actions,
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(section) }},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: func() { listed.Reload(); models.Reload() }},
	)
	choose := m.UseMemo(c, func() string { return generateChoose(services, words) }, listed.Value)
	about := w.T("A service makes the images the agent draws with its image tool. Connect one under Providers, or add its key.")
	if video {
		about = w.T("A service makes the videos the agent makes with its video tool. Connect one under Providers, or add its key.")
	}

	page := kit.PageProps{Title: noun, Note: note, Close: p.open.Close, Busy: run.Busy || (listed.Loading && listed.Ready), Actions: actions}
	if !listed.Ready {
		// The list draws once the services are read, so the command's service is chosen when the list first draws.
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}
	return kit.Browse(kit.BrowseProps[*generatev1.Service]{
		Page:   page,
		ID:     "generate-" + section,
		Items:  services,
		Choose: choose,
		Chosen: func(service *generatev1.Service) { setChosen(service) },
		Empty: kit.EmptyProps{Problem: listed.Problem, Title: w.T("No services"), About: about,
			Action: &kit.Action{Title: w.T("Open Providers"), Run: func() { nav.Open("providers", "") }}},
		Row: func(service *generatev1.Service) kit.Row {
			row := kit.Row{Key: service.GetName(), Title: kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())), Note: service.GetWords(),
				Tone: generateTone(service.GetState()), Group: generateGroup(w, service),
				Find: service.GetName() + " " + service.GetDescription() + " " + service.GetProviderTitle()}
			switch {
			case service.GetState() == generatev1.State_STATE_IN_USE:
				row.Badge = w.T("in use")
			case service.GetChosen():
				row.Badge = w.T("chosen")
			}
			return row
		},
		Detail: func(service *generatev1.Service) m.Node {
			held := models.Value
			mine := held.service == service.GetName()
			model := ""
			if mine {
				model = cmp.Or(held.current, held.listed.GetDefault())
				switch {
				case held.current == "" && model != "":
					model = w.T("%s, the default", model)
				case model == "" && service.GetModelSetting() != "":
					model = w.T("The service's default")
				}
			}
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())), service.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: service.GetWords(), Tone: generateTone(service.GetState())},
					{Name: w.T("Model"), Value: model, Code: true},
					{Name: w.T("Chosen"), Value: llamacppYes(w, service.GetChosen())},
					{Name: w.T("Account"), Value: service.GetProviderTitle()},
					{Name: w.T("Key setting"), Value: service.GetKey(), Code: true},
					{Name: w.T("Get a key at"), Value: service.GetLink(), Code: true},
				}),
			}
			if part := kit.Part(th, w.T("Notes"), kit.Items(th, core.ToneInfo, service.GetNotes()...)); part != nil {
				nodes = append(nodes, part)
			}
			// The detail lists the first models, one line each, so the buttons stay on screen. The model picker lists them all.
			var lines []m.Node
			if mine {
				offered := held.listed.GetModels()
				for _, one := range offered[:min(len(offered), generateListed)] {
					lines = append(lines, generateModelLine(generateModelProps{model: one, current: one.GetId() == cmp.Or(held.current,
						held.listed.GetDefault())}).Key(one.GetId()))
				}
				switch rest := len(offered) - generateListed; {
				case rest > 0 && service.GetModelSetting() != "":
					lines = append(lines, kit.Quiet(th, w.T("And %d more. Open the model picker to choose from them all.", rest)))
				case rest > 0:
					lines = append(lines, kit.Quiet(th, w.T("And %d more.", rest)))
				}
			}
			switch {
			case len(lines) > 0:
				nodes = append(nodes, kit.Part(th, w.T("Models"), lines...))
			case mine && models.Ready && service.GetModelSetting() == "":
				nodes = append(nodes, kit.Part(th, w.T("Models"), kit.Quiet(th, w.T("The service picks its model itself."))))
			case models.Problem != "":
				nodes = append(nodes, kit.Part(th, w.T("Models"), m.Text(models.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(service *generatev1.Service) []kit.Action {
			name, title := service.GetName(), kit.OneLine(cmp.Or(service.GetTitle(), service.GetName()))
			ready := generateReady(service.GetState())
			use := kit.Action{Key: "enter", Title: w.T("use"), Main: true, Off: off(service.GetChosen(), w.T("This service is chosen already.")), Run: func() {
				run.Do(noun, func(ctx context.Context, conn core.Conn) error {
					answer, err := generatev1connect.NewGenerateServiceClient(conn).Choose(ctx, &generatev1.ChooseRequest{Profile: profile, Kind: p.kind,
						Service: name})
					generateSaid(app, noun, answer.GetNote())
					return err
				}, listed.Reload)
			}}
			// A service that is not ready needs setting up before anything else, so that is what enter does there.
			setUp := kit.Action{Key: "enter", Title: w.T("set up"), Main: true, Run: func() { generateSetUp(nav, app, w, profile, service, listed.Reload) }}
			// Setting up a service that signs in with an account connects that account, which is a in every view.
			if generateAccount(service) {
				setUp.Title, setUp.Also = w.T("connect account"), []string{"a"}
			}
			first := []kit.Action{setUp, {Title: w.T("use"), Quiet: true, Off: use.Off, Run: use.Run}}
			if ready {
				first = []kit.Action{use}
				if service.GetKey() != "" {
					first = append(first, kit.Action{Title: w.T("change key"), Quiet: true, Run: setUp.Run})
				}
			}
			acts := append(first,
				kit.Action{Key: "e", Title: w.T("model"), Quiet: service.GetModelSetting() == "",
					Off: off(service.GetModelSetting() == "", w.T("This service has no choice of model.")), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return generateModelPicker(generatePickProps{profile: profile, kind: p.kind, service: service, close: close,
								done: func() { models.Reload() }})
						})
					}},
				kit.Action{Key: "o", Title: w.T("get a key"), Quiet: service.GetLink() == "",
					Off: off(service.GetLink() == "", w.T("This service works without a key.")),
					Run: func() { nav.Link(service.GetLink()) }},
				kit.Action{Title: w.T("service settings"), Quiet: service.GetSection() == "",
					Off: off(service.GetSection() == "", w.T("This service has no settings section.")),
					Run: func() { nav.Setting(service.GetSection()) }},
			)
			if !video {
				inUse := service.GetState() == generatev1.State_STATE_IN_USE
				var offered []*generatev1.Model
				if models.Value.service == name {
					offered = models.Value.listed.GetModels()
				}
				acts = append(acts, kit.Action{Key: "t", Title: w.T("try"), Quiet: !inUse,
					Off: off(!inUse, w.T("Only the service in use makes a trial image. Use %s first.", title)), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return generateTry(generateTryProps{profile: profile, models: offered, close: close})
						})
					}})
			}
			return acts
		},
	})
})

// generateRank orders services: the one in use, then the ready ones, then the ones that need setup.
func generateRank(service *generatev1.Service) int {
	switch {
	case service.GetState() == generatev1.State_STATE_IN_USE:
		return 0
	case generateReady(service.GetState()):
		return 1
	}
	return 2
}

// generateReady reports whether a service in state can make what it makes.
func generateReady(state generatev1.State) bool {
	switch state {
	case generatev1.State_STATE_IN_USE, generatev1.State_STATE_READY, generatev1.State_STATE_FREE:
		return true
	}
	return false
}

// generateGroup returns a service's group heading.
func generateGroup(w *lang.Language, service *generatev1.Service) string {
	if generateReady(service.GetState()) {
		return w.T("Ready")
	}
	return w.T("Needs setup")
}

// generateTone returns the tone of how ready a service is.
func generateTone(state generatev1.State) core.Tone {
	switch {
	case generateReady(state):
		return core.ToneGood
	case state == generatev1.State_STATE_UNSPECIFIED:
		return core.ToneInfo
	}
	return core.ToneWarn
}

// generateSaid tells the user the note a generation service change answered with.
func generateSaid(app *core.App, title, said string) {
	if strings.TrimSpace(said) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: title, Text: said})
	}
}

// generateSetUp does what a service needs before it runs: it asks for the service's key, opens the provider that holds the account the
// service signs in with, or opens the service's settings. done hears that a key was saved.
func generateSetUp(nav kit.Nav, app *core.App, w *lang.Language, profile string, service *generatev1.Service, done func()) {
	title := kit.OneLine(cmp.Or(service.GetTitle(), service.GetName()))
	switch {
	case generateAccount(service):
		nav.Open("providers", cmp.Or(service.GetProvider(), service.GetProviderKind()))
	case service.GetKey() != "":
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("%s key", title), Secret: true, Action: w.T("Save"), Close: close,
				About: w.T("icebath keeps the key in the profile's variable %s, away from the settings file.", service.GetKey()),
				Submit: func(ctx context.Context, typed string) error {
					typed = strings.TrimSpace(typed)
					if typed == "" {
						return errors.New(w.T("Paste the key first."))
					}
					said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
						encoded, err := icebath.EncodeValue(typed)
						if err != nil {
							return "", err
						}
						answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: service.GetKey(), Value: encoded,
							Profile: profile})
						return answer.GetNote(), err
					})
					if err == nil {
						generateSaid(app, w.As("credential", "Key"), said)
						done()
					}
					return err
				}})
		})
	default:
		nav.Setting(cmp.Or(service.GetSection(), service.GetModelSetting()))
	}
}

// generateAccount reports whether a service signs in with a provider account, so that setting it up connects the account.
func generateAccount(service *generatev1.Service) bool {
	return service.GetState() == generatev1.State_STATE_NOT_CONNECTED || service.GetProviderKind() != "" && service.GetKey() == ""
}

// generateModelProps configure the line for one model a generation service offers.
type generateModelProps struct {
	// model is the model
	model *generatev1.Model
	// current says the service makes with it now
	current bool
}

// generateListed is how many of a service's models its detail lists.
const generateListed = 8

// generateModelLine draws one model a generation service offers on one line: its name, then how fast it is, what it costs and how long
// its videos run.
var generateModelLine = m.Component(func(c *m.Ctx, p generateModelProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	model := p.model
	var about []string
	for _, part := range []string{model.GetSpeed(), model.GetPrice(), generateLength(w, model)} {
		if part = kit.OneLine(part); part != "" {
			about = append(about, part)
		}
	}
	ink, mark := th.FG, " "
	if p.current {
		ink, mark = th.Primary, "●"
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		m.Text(mark, m.NewStyle().W(1).Fixed().FGColor(th.Primary)),
		m.Text(kit.OneLine(cmp.Or(model.GetTitle(), model.GetId())), kit.Line().FGColor(ink).Shrink(1).MinW(8)),
		m.Text(strings.Join(about, ", "), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
	)
})

// generateLength says how long a model's videos are, and nothing when the model makes images.
func generateLength(w *lang.Language, model *generatev1.Model) string {
	least, most := model.GetMinDuration(), model.GetMaxDuration()
	switch {
	case least > 0 && most > 0 && least != most:
		return w.T("%d to %d seconds", least, most)
	case most > 0:
		return w.T("up to %d seconds", most)
	case least > 0:
		return w.T("from %d seconds", least)
	}
	return ""
}

// generatePickProps configure the picker for a generation service's model.
type generatePickProps struct {
	// profile is the profile to change the settings in, empty to change the window's profile
	profile string
	// kind is what the service makes, and service the service
	kind    generatev1.Kind
	service *generatev1.Service
	// done hears that the model changed, and close closes the picker
	done, close func()
}

// generateModelPicker lists a generation service's models, from the picker in its model setting, and sets the model the user picks.
var generateModelPicker = m.Component(func(c *m.Ctx, p generatePickProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	picks := "image-model:" + p.service.GetName()
	if p.kind == generatev1.Kind_KIND_VIDEO {
		picks = "video-model:" + p.service.GetName()
	}
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: p.profile, Key: p.service.GetModelSetting(),
			Picks: picks})
	}, nil)
	current := ""
	options := make([]kit.Option, 0, len(listed.Value.GetOptions())+1)
	if !slices.ContainsFunc(listed.Value.GetOptions(), func(option *configv1.Option) bool { return option.GetValue() == "" }) {
		options = append(options, kit.Option{Value: "", Title: w.T("The service's default"), About: w.T("The model the service picks itself")})
	}
	for _, option := range listed.Value.GetOptions() {
		if option.GetCurrent() {
			current = option.GetValue()
		}
		options = append(options, kit.Option{Value: option.GetValue(), Title: kit.OneLine(cmp.Or(option.GetTitle(), option.GetValue())),
			About: kit.OneLine(option.GetDescription()), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	problem := listed.Problem
	if problem == "" && listed.Ready && len(listed.Value.GetOptions()) == 0 {
		problem = listed.Value.GetNote()
	}
	title := kit.OneLine(cmp.Or(p.service.GetTitle(), p.service.GetName()))
	return kit.Pick(kit.PickProps{
		Title: w.T("%s model", title), Options: options, Current: current, Loading: !listed.Ready && listed.Problem == "", Problem: problem,
		Custom: listed.Value.GetAllowCustom(), Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*generatev1.ChooseResponse, error) {
				return generatev1connect.NewGenerateServiceClient(conn).Model(ctx, &generatev1.ModelRequest{Profile: p.profile, Kind: p.kind,
					Service: p.service.GetName(), Model: value})
			})
			if err != nil {
				return err
			}
			generateSaid(app, w.T("Model"), answer.GetNote())
			p.done()
			return nil
		},
	})
})

// generateTryProps configure the form that makes a trial image.
type generateTryProps struct {
	// profile is the profile with the image service that makes the image, empty to use the window's profile
	profile string
	// models are the models the service in use offers
	models []*generatev1.Model
	// close closes the form
	close func()
}

// generateTry asks for what to draw, the shape and the model, makes one image with the image service in use, and shows it.
var generateTry = m.Component(func(c *m.Ctx, p generateTryProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	fields := []kit.Field{
		{Key: "prompt", Label: w.T("What to draw"), Kind: kit.FieldLong, Needed: true, Hint: w.T("A lighthouse on a cliff at dusk")},
		{Key: "aspect", Label: w.T("Shape"), Kind: kit.FieldChoice, Value: "square", Options: []kit.Option{
			{Value: "square", Title: w.T("Square")},
			{Value: "landscape", Title: w.T("Landscape")},
			{Value: "portrait", Title: w.T("Portrait")},
		}},
	}
	if len(p.models) > 0 {
		options := []kit.Option{{Value: "", Title: w.T("The model the service makes with now")}}
		for _, model := range p.models {
			options = append(options, kit.Option{Value: model.GetId(), Title: kit.OneLine(cmp.Or(model.GetTitle(), model.GetId())),
				About: kit.OneLine(model.GetPrice())})
		}
		fields = append(fields, kit.Field{Key: "model", Label: w.T("Model"), Kind: kit.FieldChoice, Options: options})
	}
	return kit.Form(kit.FormProps{
		Title: w.T("Try image generation"), Action: w.T("Make"), Close: p.close, Fields: fields,
		About: w.T("The service in use makes one image, outside any session. It may cost what the service charges for an image."),
		Submit: func(ctx context.Context, values map[string]string) error {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*generatev1.GenerateResponse, error) {
				return generatev1connect.NewGenerateServiceClient(conn).Generate(ctx, &generatev1.GenerateRequest{Profile: p.profile,
					Prompt: strings.TrimSpace(values["prompt"]), Aspect: values["aspect"], Model: values["model"], MaxBytes: 16 << 20,
					RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			if !answer.GetSuccess() {
				return errors.New(cmp.Or(answer.GetError(), w.T("The service did not make an image.")))
			}
			nav.Ask(func(close func()) m.Node {
				return generateShown(generateShownProps{profile: p.profile, answer: answer, close: close})
			})
			return nil
		},
	})
})

// generateShownProps configure the dialog that shows a trial image.
type generateShownProps struct {
	// profile is the profile that made the image, empty when the window's profile made it
	profile string
	// answer is what the service made
	answer *generatev1.GenerateResponse
	// close closes the dialog
	close func()
}

// generateShown draws a trial image with the service and the model that made it and where it is kept.
var generateShown = m.Component(func(c *m.Ctx, p generateShownProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	picture := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*m.Framebuffer, error) {
		data, err := generatePicture(ctx, conn, p.profile, session, p.answer)
		if err != nil || len(data) == 0 {
			return nil, err
		}
		decoded, err := pictures.Decode(data, 2048, 2048)
		if err != nil {
			return nil, err
		}
		return m.FramebufferFromImage(decoded), nil
	}, nil)
	where := p.answer.GetImage()
	remote := strings.HasPrefix(where, "http://") || strings.HasPrefix(where, "https://")
	width := kit.DialogWidth(win.W, 110)
	height := max(8, win.H-16)
	var body m.Node
	switch {
	case picture.Value != nil:
		body = m.ImageView(m.ImageViewProps{Framebuffer: picture.Value, Fit: m.FitContain, Style: m.NewStyle().W(width - 4).H(height)})
	case picture.Problem != "":
		body = m.Text(picture.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !picture.Ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Drawing the image")})
	default:
		body = kit.Quiet(th, w.T("The service keeps the image at the address below. Open it to see it."))
	}
	footer := []m.Node{m.Spacer()}
	if remote {
		footer = append(footer, m.Button(m.ButtonProps{ID: "generate-open", Label: w.T("Open"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { nav.Link(where) }}))
	}
	footer = append(footer, m.Button(m.ButtonProps{ID: "generate-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
		OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Trial image"), Width: width, OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, footer...)},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			body,
			kit.Facts([]kit.Fact{
				{Name: w.T("Made by"), Value: p.answer.GetProvider()},
				{Name: w.T("Model"), Value: p.answer.GetModel(), Code: true},
				{Name: w.T("Kept at"), Value: where, Code: true},
			}),
		))
})

// generatePicture returns a trial image's bytes: from the data in the answer, or as a preview the server draws from the file on its
// computer. A remote address gives nothing, since the user's browser shows it.
func generatePicture(ctx context.Context, conn core.Conn, profile, session string, answer *generatev1.GenerateResponse) ([]byte, error) {
	if address := answer.GetImageData(); address != "" {
		head, body, ok := strings.Cut(address, ",")
		if ok && strings.HasSuffix(head, ";base64") {
			return base64.StdEncoding.DecodeString(body)
		}
	}
	where := answer.GetImage()
	if where == "" || strings.HasPrefix(where, "http://") || strings.HasPrefix(where, "https://") {
		return nil, nil
	}
	stream, err := generatev1connect.NewGenerateServiceClient(conn).Preview(ctx, &generatev1.PreviewRequest{Profile: profile, SessionId: session,
		Path: where})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var data []byte
	for {
		part, err := stream.Receive()
		switch {
		case errors.Is(err, io.EOF):
			return data, nil
		case err != nil:
			return nil, err
		case part.GetExpired() != "":
			return nil, errors.New(part.GetExpired())
		}
		if data == nil && part.GetSize() > 0 {
			data = make([]byte, 0, part.GetSize())
		}
		data = append(data, part.GetData()...)
		if part.GetDone() {
			return data, nil
		}
	}
}
