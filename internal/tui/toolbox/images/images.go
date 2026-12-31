// Package images is the Images and video page of the Toolbox: the services and models that make pictures and videos for the agent.
package images

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "images", Title: "Images and video", Aliases: []string{"pictures", "generate", "video"},
		Targets: []string{"videos", "generate.images", "generate.videos"},
		Areas:   []string{"image_gen", "video_gen"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

const (
	images = generatev1.Kind_KIND_IMAGE
	videos = generatev1.Kind_KIND_VIDEO
)

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Images and video", kit.UseTabs(c, v, "images", func(v shell.Visit) string {
		if v.Target == "videos" || v.Target == "generate.videos" || strings.HasPrefix(v.Argument, "video") {
			return "videos"
		}
		return "images"
	}),
		ui.Part{ID: "images", Label: "Images", Content: kit.Tab("images", services(images))},
		ui.Part{ID: "videos", Label: "Videos", Content: kit.Tab("videos", services(videos))},
		settingsform.Part("images", v))
})

var services = component.New(func(c *state.Ctx, kind generatev1.Kind) element.Node {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	signing, sign := state.UseState[*generatev1.Service](c, nil)
	picking, pick := state.UseState[*generatev1.Service](c, nil)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*generatev1.ListResponse, error) {
		return generatev1connect.NewGenerateServiceClient(conn).List(ctx, &generatev1.ListRequest{Kind: kind})
	}, kind)
	choose := link.Do(c, link.Act[string]{Name: "Choose the service", Done: func(string, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			done, err := generatev1connect.NewGenerateServiceClient(conn).Choose(ctx, &generatev1.ChooseRequest{Kind: kind, Service: name})
			return link.Did(done.GetNote()), err
		}})
	turn := link.Do(c, link.Act[bool]{Name: "Turn videos on or off", Done: func(bool, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
			done, err := generatev1connect.NewGenerateServiceClient(conn).Videos(ctx, &generatev1.VideosRequest{On: on})
			return link.Did(done.GetNote()), err
		}})
	byHand := ui.UseInBrowser(c, "Make one yourself", "w", "images", "")

	var dialog element.Node
	switch {
	case signing != nil:
		subject := icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: signing.GetProviderKind()}
		if signing.GetProvider() != "" {
			subject = icebath.SignInSubject{Kind: icebath.SignInProvider, Name: signing.GetProvider()}
		}
		dialog = signin.Dialog(signin.DialogProps{Title: "Sign in to " + signing.GetProviderTitle(), Close: func() { sign(nil) },
			Props: signin.Props{Subject: subject, Done: func(*icebath.SignedIn) { listed.Reload() }}})
	case picking != nil:
		dialog = signin.Frame("The model of "+kit.Plain(picking.GetTitle()), func() { pick(nil) }, models(modelsProps{kind, picking.GetName(), picking.GetModelSetting(), func() { pick(nil); listed.Reload() }}))
	}
	return element.Fragment(dialog, ui.Show(listed, func(all *generatev1.ListResponse) element.Node {
		var page []ui.Command
		if kind == videos {
			page = append(page, ui.Do(map[bool]string{true: "Turn videos off", false: "Turn videos on"}[all.GetOn()], "t", turn, !all.GetOn()))
		}
		if all.GetChosen() != "" {
			page = append(page, ui.Do("Choose automatically", "a", choose, ""))
		}
		if kind == images {
			page = append(page, byHand)
		}
		return ui.Page([]element.Node{serving(kind, all), ui.Buttons(false, page...)}, ui.Browse(ui.Browser[*generatev1.Service]{
			Label: "Services", Items: ordered(all.GetServices()), Key: (*generatev1.Service).GetName, Row: row, Page: page,
			Text: func(s *generatev1.Service) string { return s.GetDescription() },
			Commands: func(s *generatev1.Service) []ui.Command {
				var list []ui.Command
				switch s.GetState() {
				case generatev1.State_STATE_NEEDS_KEY:
					list = append(list, ui.Can("Set its API key", "y", func() { nav.Setting(s.GetKey()) }))
				case generatev1.State_STATE_NOT_CONNECTED:
					list = append(list, ui.Can("Sign in", "i", func() { sign(s) }))
				case generatev1.State_STATE_NEEDS_SETUP:
					list = append(list, ui.Can("Set it up", "y", func() { nav.Setting(s.GetSection()) }))
				}
				if !s.GetChosen() && usable(s) {
					list = append(list, ui.Do("Use it", "u", choose, s.GetName()))
				}
				if s.GetModelSetting() != "" {
					list = append(list, ui.Can("Choose its model", "m", func() { pick(s) }))
				}
				if s.GetLink() != "" && s.GetState() == generatev1.State_STATE_NEEDS_KEY {
					list = append(list, ui.Can("Get a key", "o", func() { l.Follow(s.GetLink()) }))
				}
				return list
			},
			Detail: func(s *generatev1.Service) element.Node { return detail(detailProps{s, kind}) },
			Empty:  ui.Empty("No services", "The server knows no service that makes these.", ui.Can("Read again", "r", listed.Reload))}))
	}))
})

// serving says what makes the pictures now, or what keeps the agent from making any.
func serving(kind generatev1.Kind, all *generatev1.ListResponse) element.Node {
	what := map[generatev1.Kind]string{images: "Images", videos: "Videos"}[kind]
	switch {
	case !all.GetOn():
		return ui.Status(ui.Off, cmp.Or(all.GetHindrance(), what+" are off."))
	case all.GetHindrance() != "" && all.GetChosen() == "": // Nothing is set up, so nothing broke.
		return ui.Status(ui.Off, all.GetHindrance())
	case all.GetHindrance() != "":
		return ui.Status(ui.Failed, all.GetHindrance())
	}
	return ui.Status(ui.Good, what+" are made by "+kit.Plain(all.GetServing())+".")
}

// ordered puts the service in use and a chosen one that does not work first, then those that can be used.
func ordered(all []*generatev1.Service) []*generatev1.Service {
	rank := func(s *generatev1.Service) int {
		switch {
		case s.GetChosen() && !usable(s):
			return 0
		case s.GetState() == generatev1.State_STATE_IN_USE:
			return 1
		case usable(s):
			return 2
		}
		return 3
	}
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b *generatev1.Service) int { return rank(a) - rank(b) })
	return all
}

func usable(s *generatev1.Service) bool {
	return slices.Contains([]generatev1.State{generatev1.State_STATE_IN_USE, generatev1.State_STATE_READY, generatev1.State_STATE_FREE}, s.GetState())
}

func row(s *generatev1.Service) ui.Row {
	r := ui.Row{Name: kit.Plain(s.GetTitle()), About: kit.Plain(s.GetDescription()), Status: s.GetWords(), State: ui.Off}
	switch {
	case s.GetState() == generatev1.State_STATE_IN_USE:
		r.State = ui.Good
	case usable(s):
		r.State = ui.Plain
	case s.GetChosen():
		r.State, r.Status = ui.Failed, "Chosen: "+s.GetWords()
	}
	return r
}

type detailProps struct {
	service *generatev1.Service
	kind    generatev1.Kind
}

var detail = component.New(func(c *state.Ctx, p detailProps) element.Node {
	s := p.service
	model := useModel(c, s.GetModelSetting(), s)
	var facts []ui.Fact
	if s.GetProviderTitle() != "" {
		f := ui.Fact{Label: "Account", Value: kit.Plain(s.GetProviderTitle())}
		if s.GetProvider() == "" {
			f.Notes = []string{"None is connected."}
		}
		facts = append(facts, f)
	}
	for i, note := range s.GetNotes() {
		facts = append(facts, ui.Fact{Label: map[bool]string{true: "What to know"}[i == 0], Value: kit.Plain(note)})
	}
	var uses element.Node
	if s.GetModelSetting() != "" {
		uses = ui.Show(model, func(id string) element.Node {
			return ui.Sheet(ui.Fact{Label: "Model", Value: kit.Plain(cmp.Or(id, "The service's default"))})
		})
	}
	return kit.Stack(component.Text(kit.Plain(s.GetDescription()), ui.Prose), component.Col(component.Props{FlexShrink: style.Off}, ui.Sheet(facts...), uses))
})

// useModel reads the model a service is set to, empty for its default. keys has it read again.
func useModel(c *state.Ctx, setting string, keys ...any) link.Data[string] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		if setting == "" {
			return "", nil
		}
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: setting})
		value := strings.TrimSpace(got.GetSetting().GetValue())
		if text, err := strconv.Unquote(value); err == nil {
			value = text
		}
		if value = strings.Trim(value, "'"); value == "null" {
			value = ""
		}
		return value, err
	}, append([]any{setting}, keys...)...)
}

type modelsProps struct {
	kind             generatev1.Kind
	service, setting string
	done             func()
}

// models chooses the model of a service, or types its ID for a service that lists none.
var models = component.New(func(c *state.Ctx, p modelsProps) element.Node {
	now := useModel(c, p.setting)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*generatev1.ModelsResponse, error) {
		return generatev1connect.NewGenerateServiceClient(conn).Models(ctx, &generatev1.ModelsRequest{Kind: p.kind, Service: p.service})
	}, p.kind, p.service)
	tell := kit.UseTell(c)
	save := link.Do(c, link.Act[string]{Name: "Choose the model", Inline: true,
		Done: func(_ string, out link.Outcome) { tell("Model chosen", out); p.done() },
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			done, err := generatev1connect.NewGenerateServiceClient(conn).Model(ctx, &generatev1.ModelRequest{Kind: p.kind, Service: p.service, Model: id})
			return link.Did(done.GetNote()), err
		}})
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Outcome(save), ui.Show(listed, func(all *generatev1.ModelsResponse) element.Node {
		chosen, _ := now.Value()
		if len(all.GetModels()) == 0 {
			return typed(typedProps{chosen, save})
		}
		return modelList(modelListProps{append([]*generatev1.Model{{Title: "The service's default", Strengths: all.GetDefault()}}, all.GetModels()...), chosen, save})
	}))
})

type typedProps struct {
	now  string
	save link.Doing[string, struct{}]
}

var typed = component.New(func(c *state.Ctx, p typedProps) element.Node {
	value := state.UseBinding(c, state.Default(p.now))
	return component.Form(component.FormProps[string]{Field: component.Field[string]{Value: value}, Action: p.save.Submit, Render: func(value state.Binding[string]) element.Node {
		return component.Col(component.Props{Gap: 1}, ui.Quiet("The service lists no models, so it takes the ID as you type it.", ui.Prose),
			kit.Entry{Label: "Model ID", First: true, Hint: "Empty goes back to the service's default"}.In(value),
			component.Button(component.ButtonProps{Props: component.Props{Label: "Save", AlignSelf: style.Start}, Submit: true}))
	}})
})

type modelListProps struct {
	all  []*generatev1.Model
	now  string
	save link.Doing[string, struct{}]
}

var modelList = component.New(func(c *state.Ctx, p modelListProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return component.List(component.ListProps[*generatev1.Model]{Collection: component.Collection[*generatev1.Model]{
		Props: component.Props{Label: "Models", Height: style.Cells(min(2*len(p.all)+2, 16)), FlexShrink: style.On, MinHeight: 5}, Ref: list, Items: p.all,
		ItemKey: func(m *generatev1.Model) string { return "model:" + m.GetId() }, ItemText: func(m *generatev1.Model) string { return m.GetTitle() + " " + m.GetId() },
		Selected: state.Default("model:" + p.now), Filter: component.Filter{Show: len(p.all) > 8, Placeholder: "Press / to search"},
		OnActivate: func(e component.Entry[*generatev1.Model]) { p.save.Run(e.Item.GetId()) }},
		RowHeight: func(*generatev1.Model, int) int { return 2 },
		Render: func(e component.Entry[*generatev1.Model]) element.Node {
			mark := ui.Plain
			if on, going := p.save.On(); going && on == e.Item.GetId() {
				mark = ui.Working
			} else if e.Item.GetId() == p.now {
				mark = ui.Good
			}
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Col(component.Props{Style: ui.Fill},
				component.Text(kit.Plain(cmp.Or(e.Item.GetTitle(), e.Item.GetId())), ui.Line), ui.Quiet(kit.Plain(about(e.Item)), ui.Line)))
		}})
})

// about says what a model is like in one line.
func about(m *generatev1.Model) string {
	length := ""
	if m.GetMaxDuration() > 0 {
		length = strconv.Itoa(int(m.GetMinDuration())) + " to " + strconv.Itoa(int(m.GetMaxDuration())) + " seconds"
	}
	return strings.Join(slices.DeleteFunc([]string{m.GetStrengths(), m.GetSpeed(), m.GetPrice(), length}, func(s string) bool { return s == "" }), " · ")
}
