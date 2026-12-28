package browser

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// mediaProps are the props for mediaView.
type mediaProps struct {
	aim
	video bool // True for videos, false for images
}

// media is the shared context for the view's parts: the services that make one kind of media.
type media struct {
	desk
	client generatev1connect.GenerateServiceClient
	kind   generatev1.Kind
	set    values // Setting values for the kind
}

// video reports whether the kind is video.
func (m media) video() bool {
	return m.kind == generatev1.Kind_KIND_VIDEO
}

// section returns the kind's section in the settings.
func (m media) section() string {
	if m.video() {
		return "video_gen"
	}
	return "image_gen"
}

// told returns a function that shows the server's note about a choice in a toast, and then calls done.
func (m media) told(title string, done func()) func(answer *generatev1.ChooseResponse, err error) error {
	return func(answer *generatev1.ChooseResponse, err error) error {
		if err != nil {
			return err
		}
		m.env.Notify(style.Success, title, answer.GetNote())
		if done != nil {
			done()
		}
		return nil
	}
}

// mediaView shows the services that make images or videos and their models, makes images, and previews the session's images. Its argument
// is a verb for /images or /videos, a service, or words to search for among the services.
var mediaView = component.New(func(c *state.Ctx, props mediaProps) element.Node {
	env := kit.Use(c)
	m := media{desk: desk{env: env, profile: props.profile}, client: generatev1connect.NewGenerateServiceClient(env.Conn()),
		kind: generatev1.Kind_KIND_IMAGE}
	if props.video {
		m.kind = generatev1.Kind_KIND_VIDEO
	}
	listed := kit.UseQuery(c, func(ctx context.Context) (*generatev1.ListResponse, error) {
		return m.client.List(ctx, &generatev1.ListRequest{Profile: m.profile, Kind: m.kind})
	}, m.profile, props.video)
	keys := []string{m.section()}
	for _, s := range listed.Value.GetServices() {
		if s.GetModelSetting() != "" {
			keys = append(keys, s.GetModelSetting())
		}
	}
	m.set = useSettings(c, m.desk, keys...)
	useChanged(c, m.set.stamp(), listed.Reload)
	// The image is kept while the user looks at another part.
	made := state.UseMemo(c, func() *state.Store[studio] { return state.NewStore(studio{aspect: "square"}) }, state.OnMount)
	tab, show := state.UseState(c, props.start())
	service, choose := state.UseState(c, props.service())

	r := listed.Value
	actions := []kit.Action{
		{Label: kit.T("Turn video generation on"), Key: "v", Primary: true, Hidden: !props.video || !listed.Loaded || r.GetOn(),
			Run: func(ctx context.Context) error {
				return m.told(kit.T("Video generation"), listed.Reload)(m.client.Videos(ctx, &generatev1.VideosRequest{Profile: m.profile, On: true}))
			}},
		{Label: kit.T("Turn video generation off"), Key: "v", Hidden: !props.video || !r.GetOn(),
			Run: func(ctx context.Context) error {
				return m.told(kit.T("Video generation"), listed.Reload)(m.client.Videos(ctx, &generatev1.VideosRequest{Profile: m.profile}))
			}},
		{Label: kit.T("Choose the service automatically"), Key: "a", Run: func(ctx context.Context) error {
			return m.told(kit.T("Choose the service automatically"), listed.Reload)(
				m.client.Choose(ctx, &generatev1.ChooseRequest{Profile: m.profile, Kind: m.kind}))
		}},
		{Label: kit.T("Settings"), Key: "e", Do: func() { m.settings(m.section()) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}
	says := kit.T("The agent makes images with one of these services. You can also make an image here yourself.")
	if props.video {
		says = kit.T("The agent makes videos with one of these services while video generation is on.")
	}
	panels := []component.Panel{
		{Item: component.Item{ID: "services", Label: kit.T("Services")}, Content: kit.Load(listed, func(r *generatev1.ListResponse) element.Node {
			return makers(makersProps{media: m, listed: r, start: props.verb(), words: props.search(r), reload: listed.Reload,
				models: func(name string) {
					choose(name)
					show("models")
				}})
		})},
		{Item: component.Item{ID: "models", Label: kit.T("Models")}, Content: modelsTab(modelsProps{media: m, services: r.GetServices(),
			service: service, choose: choose, with: func(model string) {
				made.Update(func(s studio) studio {
					s.model = model
					return s
				})
				show("make")
			}})},
	}
	if !props.video {
		panels = append(panels,
			component.Panel{Item: component.Item{ID: "make", Label: kit.T("Make an image")}, Content: makeTab(makeProps{media: m, made: made})},
			component.Panel{Item: component.Item{ID: "preview", Label: kit.T("Preview a file")},
				Content: previewTab(previewProps{media: m, start: props.rest(1)})},
		)
	}
	if tab == "make" || tab == "preview" {
		// The picture needs the space.
		says, actions = "", nil
	}
	return kit.Body(kit.BodyProps{About: says, Actions: actions},
		about(m.profile),
		making(m, listed),
		component.Tabs(component.TabsProps{Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Bind(tab, show)}),
	)
})

// start returns the part of the view to show first for the argument.
func (p mediaProps) start() string {
	switch p.verb() {
	case "models", "model":
		return "models"
	case "make", "preview":
		if !p.video {
			return p.verb()
		}
	}
	return "services"
}

// service returns the service to list models for, from the argument. Empty means the service in use.
func (p mediaProps) service() string {
	if p.verb() == "models" {
		return strings.ToLower(p.word(1))
	}
	return ""
}

// search returns the argument as search words for the services, unless it is a verb or a service name.
func (p mediaProps) search(r *generatev1.ListResponse) string {
	switch p.verb() {
	case "", "status", "on", "off", "auto", "models", "model", "make", "preview":
		return ""
	}
	if len(p.words) == 1 {
		for _, s := range r.GetServices() {
			if strings.EqualFold(s.GetName(), p.words[0]) {
				return ""
			}
		}
	}
	return p.rest(0)
}

// making shows which service currently makes this kind of media, or what prevents it.
func making(m media, listed kit.Query[*generatev1.ListResponse]) element.Node {
	r := listed.Value
	how := kit.T("It was chosen automatically.")
	if r.GetChosen() != "" && r.GetChosen() != "auto" {
		how = kit.T("It was chosen in the settings.")
	}
	switch {
	case !listed.Loaded:
		return nil
	case !r.GetOn():
		return kit.Banner(style.Warning, kit.Or(r.GetHindrance(), kit.T("Video generation is off, so the agent cannot make videos.")))
	case r.GetHindrance() != "":
		return kit.Banner(style.Warning, r.GetHindrance())
	case r.GetServing() == "" && m.video():
		return kit.Banner(style.Warning, kit.T("No service is ready to make videos."))
	case r.GetServing() == "":
		return kit.Banner(style.Warning, kit.T("No service is ready to make images."))
	case m.video():
		return kit.Banner(style.Success, kit.T("%s makes the videos.", r.GetServing())+" "+how)
	}
	return kit.Banner(style.Success, kit.T("%s makes the images.", r.GetServing())+" "+how)
}

type makersProps struct {
	media
	listed *generatev1.ListResponse
	start  string
	words  string
	reload func()
	models func(service string)
}

// makers is the table of services for one kind of media, with details about the selected service.
var makers = component.New(func(c *state.Ctx, props makersProps) element.Node {
	m, env := props.media, props.env
	words, look := state.UseState(c, props.words)
	services := matching(props.listed.GetServices(), words)
	selected, row := useRow(c, services, (*generatev1.Service).GetName, props.start)
	var detail, found element.Node
	if row != nil {
		detail = kit.Panel(kit.Or((*row).GetTitle(), (*row).GetName()), makerDetail(*row, m.set.text((*row).GetModelSetting())))
	}
	if words != "" {
		found = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Quiet(kit.T("Services that match \"%s\".", words)),
			kit.Buttons(kit.Action{Label: kit.T("Show all"), Do: func() { look("") }}))
	}
	return column(found, kit.Split("media-services", 0.5, kit.Table(kit.TableProps[*generatev1.Service]{
		Label: kit.T("Services"), Items: services, Key: (*generatev1.Service).GetName, Selected: selected, Empty: kit.T("No services match."),
		Columns: []kit.Column[*generatev1.Service]{
			{Title: kit.T("Service"), Width: style.Fr(3), Text: func(s *generatev1.Service) string { return kit.Or(s.GetTitle(), s.GetName()) }},
			{Title: kit.T("State"), Width: style.Fr(3), Text: func(s *generatev1.Service) string { return kit.Or(s.GetWords(), kit.Enum(s.GetState())) },
				Tone: func(s *generatev1.Service) style.Tone { return readiness(s.GetState()) }},
			{Title: kit.T("Chosen"), Width: 9, Text: func(s *generatev1.Service) string { return yes(s.GetChosen()) }},
		},
		Actions: func(s *generatev1.Service) []kit.Action {
			title := kit.Or(s.GetTitle(), s.GetName())
			return []kit.Action{
				{Label: kit.T("Use this service"), Key: "u", Primary: !s.GetChosen(), Disabled: s.GetChosen(), Run: func(ctx context.Context) error {
					return m.told(title, props.reload)(m.client.Choose(ctx, &generatev1.ChooseRequest{Profile: m.profile, Kind: m.kind, Service: s.GetName()}))
				}},
				{Label: kit.T("Show models"), Key: "m", Do: func() { props.models(s.GetName()) }},
				{Label: kit.T("Enter the API key"), Key: "k", Hidden: s.GetKey() == "", Do: func() {
					hint := ""
					if s.GetLink() != "" {
						hint = kit.T("Get a key at %s.", s.GetLink())
					}
					env.Prompt(kit.Prompt{Title: title, Label: kit.T("API key"), Secret: true, Hint: hint,
						Submit: func(ctx context.Context, value string) error {
							return m.save(ctx, title, props.reload, icebath.SettingValue{Key: s.GetKey(), Value: strings.TrimSpace(value)})
						}})
				}},
				{Label: kit.T("Get a key"), Key: "g", Hidden: s.GetLink() == "", Do: func() { env.OpenLink(s.GetLink()) }},
				{Label: kit.T("Open the account"), Key: "i", Hidden: s.GetProviderKind() == "",
					Do: func() { env.Open("providers", kit.Or(s.GetProvider(), s.GetProviderKind())) }},
				{Label: kit.T("More settings"), Key: "o", Hidden: s.GetSection() == "", Do: func() { m.settings(s.GetSection()) }},
			}
		},
	}), detail))
})

// matching returns the services with every search word in their name, title or description. The /images and /videos commands search the
// same way.
func matching(all []*generatev1.Service, words string) []*generatev1.Service {
	var found []*generatev1.Service
	for _, s := range all {
		text, has := strings.ToLower(s.GetName()+" "+s.GetTitle()+" "+s.GetDescription()), true
		for _, word := range strings.Fields(strings.ToLower(words)) {
			has = has && strings.Contains(text, word)
		}
		if has {
			found = append(found, s)
		}
	}
	return found
}

// readiness returns the tone for a service's state.
func readiness(s generatev1.State) style.Tone {
	switch s {
	case generatev1.State_STATE_IN_USE, generatev1.State_STATE_READY, generatev1.State_STATE_FREE:
		return style.Success
	case generatev1.State_STATE_UNSPECIFIED:
		return style.Neutral
	}
	return style.Warning
}

// makerDetail shows everything known about a service. The model is the value of its model setting.
func makerDetail(s *generatev1.Service, model string) element.Node {
	children := []element.Node{
		component.Text(s.GetDescription()),
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: kit.Or(s.GetWords(), kit.Enum(s.GetState())), Tone: readiness(s.GetState())},
			kit.Fact{Label: kit.T("Name"), Value: s.GetName()},
			kit.Fact{Label: kit.T("Model"), Value: kit.Or(model, kit.T("The service's default"))},
			kit.Fact{Label: kit.T("API key"), Value: s.GetKey()},
			kit.Fact{Label: kit.T("Get a key at"), Value: s.GetLink()},
			kit.Fact{Label: kit.T("Account"), Value: s.GetProviderTitle()},
			kit.Fact{Label: kit.T("Settings"), Value: s.GetSection()},
		),
	}
	for _, note := range s.GetNotes() {
		children = append(children, kit.Quiet(note))
	}
	return scroll(children...)
}

type modelsProps struct {
	media
	services []*generatev1.Service
	service  string // Service to list models for. Empty means the service in use.
	choose   func(service string)
	with     func(model string) // Opens the image form with a model
}

// modelsTab lists a service's models and sets the model it uses.
var modelsTab = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	m, env := props.media, props.env
	listed := kit.UseQuery(c, func(ctx context.Context) (*generatev1.ModelsResponse, error) {
		return m.client.Models(ctx, &generatev1.ModelsRequest{Profile: m.profile, Kind: m.kind, Service: props.service})
	}, m.profile, props.service)
	setting, title, current := "", kit.T("The service in use"), false
	for _, s := range props.services {
		if s.GetName() == props.service || props.service == "" && s.GetState() == generatev1.State_STATE_IN_USE {
			setting, title, current = s.GetModelSetting(), kit.Or(s.GetTitle(), s.GetName()), s.GetState() == generatev1.State_STATE_IN_USE
		}
	}
	model := m.set.text(setting)
	set := func(ctx context.Context, id string) error {
		return m.told(title, listed.Reload)(m.client.Model(ctx,
			&generatev1.ModelRequest{Profile: m.profile, Kind: m.kind, Service: props.service, Model: id}))
	}
	picks := "image-model"
	if m.video() {
		picks = "video-model"
	}
	if props.service != "" {
		picks += ":" + props.service
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Models"), Actions: []kit.Action{
		{Label: kit.T("Choose a service"), Key: "s", Do: func() {
			options := []kit.Choice{{Value: "", Label: kit.T("The service in use")}}
			for _, s := range props.services {
				options = append(options, kit.Choice{Value: s.GetName(), Label: s.GetTitle(), Badge: s.GetWords()})
			}
			env.Choose(kit.Choosing{Title: kit.T("Choose a service"), Options: options, Pick: func(_ context.Context, name string) error {
				props.choose(name)
				return nil
			}})
		}},
		{Label: kit.T("Pick or type a model"), Key: "p", Do: func() {
			env.PickOption(kit.OptionPick{Title: kit.T("Model for %s", title), Picks: picks,
				Pick: func(ctx context.Context, o *configv1.Option) error { return set(ctx, o.GetValue()) }})
		}},
		{Label: kit.T("Use the default model"), Key: "b", Disabled: model == "", Run: func(ctx context.Context) error { return set(ctx, "") }},
	}},
		kit.Quiet(kit.T("Models for %s.", title)),
		kit.Load(listed, func(r *generatev1.ModelsResponse) element.Node {
			columns := []kit.Column[*generatev1.Model]{
				{Title: kit.T("Set"), Width: 8, Text: func(o *generatev1.Model) string {
					switch {
					case o.GetId() == model:
						return kit.T("In use")
					case o.GetId() == r.GetDefault():
						return kit.T("Default")
					}
					return ""
				}, Tone: func(o *generatev1.Model) style.Tone { return inUse(o.GetId() == model) }},
				{Title: kit.T("Model"), Width: style.Fr(2), Text: func(o *generatev1.Model) string { return kit.Or(o.GetTitle(), o.GetId()) }},
				{Title: kit.T("Speed"), Width: 10, Text: (*generatev1.Model).GetSpeed},
				{Title: kit.T("Price"), Width: style.Fr(1), Text: (*generatev1.Model).GetPrice},
			}
			if m.video() {
				columns = append(columns, kit.Column[*generatev1.Model]{Title: kit.T("Length"), Width: 9, Text: length})
			}
			columns = append(columns, kit.Column[*generatev1.Model]{Title: kit.T("Good at"), Width: style.Fr(2), Quiet: true,
				Text: (*generatev1.Model).GetStrengths})
			return kit.Table(kit.TableProps[*generatev1.Model]{
				Label: kit.T("Models"), Items: r.GetModels(), Key: (*generatev1.Model).GetId, Filter: len(r.GetModels()) > 8, Columns: columns,
				Empty:  kit.T("The service does not list any models. Choose \"Pick or type a model\" and enter a model ID."),
				OnOpen: func(o *generatev1.Model) { env.Show(kit.Or(o.GetTitle(), o.GetId()), modelDetail(o)) },
				Actions: func(o *generatev1.Model) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Use this model"), Key: "u", Primary: true, Disabled: o.GetId() == model,
							Run: func(ctx context.Context) error { return set(ctx, o.GetId()) }},
						{Label: kit.T("Make an image with it"), Key: "w", Hidden: m.video() || !current, Do: func() { props.with(o.GetId()) }},
					}
				},
			})
		}),
	)
})

// length returns how long a model's videos are, in seconds.
func length(o *generatev1.Model) string {
	least, most := o.GetMinDuration(), o.GetMaxDuration()
	switch {
	case most == 0 && least == 0:
		return "-"
	case most == 0:
		return kit.T("from %d s", least)
	case least == 0 || least == most:
		return kit.T("%d s", most)
	}
	return kit.T("%d-%d s", least, most)
}

// modelDetail shows everything known about a model.
func modelDetail(o *generatev1.Model) element.Node {
	long := length(o)
	if long == "-" {
		long = ""
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("ID"), Value: o.GetId()},
		kit.Fact{Label: kit.T("Name"), Value: o.GetTitle()},
		kit.Fact{Label: kit.T("Speed"), Value: o.GetSpeed()},
		kit.Fact{Label: kit.T("Good at"), Value: o.GetStrengths()},
		kit.Fact{Label: kit.T("Price"), Value: o.GetPrice()},
		kit.Fact{Label: kit.T("Input"), Value: strings.Join(o.GetModalities(), ", ")},
		kit.Fact{Label: kit.T("Length"), Value: long},
	)
}
