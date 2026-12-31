package extensions

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// petWidget is the widget the server shows a pet in.
const petWidget = "icebath/pet"

// showing is a widget to show, with what it opens with. seq tells two openings of one widget apart.
type showing struct {
	key, argument string
	seq           int
}

// item is a row of the widgets: a widget, a pet, or a pet that cannot be shown.
type item struct {
	widget *extensionsv1.Widget
	pet    *petv1.Pet
	broken *petv1.Broken
}

func keyOf(w *extensionsv1.Widget) string { return w.GetExtension() + "/" + w.GetKey() }

func (i item) key() string {
	switch {
	case i.widget != nil:
		return keyOf(i.widget)
	case i.pet != nil:
		return "pet:" + i.pet.GetName()
	}
	return "broken pet:" + i.broken.GetName()
}

func (i item) group() string {
	if i.widget != nil {
		return "Widgets"
	}
	return "Pets"
}

// shownMark starts the key of the step of the history that shows a widget, so Esc closes the widget.
const shownMark = "show:"

// shows lists the widgets and the pets, and shows the one that is open in their place.
var shows = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here, l := state.Use(c, ui.Here), state.Use(c, link.Current)
	asked, ask := state.UseState(c, showing{})
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]*extensionsv1.Widget), opts icebath.FollowOptions) error {
		return w.FollowWidgets(ctx, icebath.ListFollow{Pause: opts.Pause, PauseMost: opts.PauseMost, Events: opts.Events}, emit)
	})
	pets := link.Load(c, func(ctx context.Context, conn link.Conn) (*petv1.ListResponse, error) {
		return petv1connect.NewPetServiceClient(conn).List(ctx, &petv1.ListRequest{})
	}).On(c, "pet")
	all, ready := now.Value()
	show := func(key, argument string) {
		ask(showing{key, argument, asked.seq + 1})
		name := key
		if at := find(all, key); at != nil {
			name = "/" + at.GetSpec().GetId()
		}
		here.Open(shownMark+key, kit.Plain(name))
	}
	shell.UseVisit(c, v, func(v shell.Visit) {
		if key, argument, ok := askedWidget(v); ok {
			show(key, argument)
		}
	})

	want := showing{}
	if here.Item == shownMark+asked.key && asked.key != "" {
		want = asked
	}
	more := ui.UseInBrowser(c, "Get and hatch pets", "w", "extensions", "pets")
	list := ui.Show(now, func(all []*extensionsv1.Widget) element.Node {
		kept, _ := pets.Value()
		return ui.Browse(ui.Browser[item]{Label: "Widgets", Items: items(all, kept), Key: item.key, Group: item.group, Row: itemRow, Detail: itemDetail, Page: []ui.Command{more},
			Commands: func(i item) []ui.Command {
				switch {
				case i.widget != nil:
					return []ui.Command{ui.Can("Show it", "o", func() { show(keyOf(i.widget), "") })}
				case i.pet != nil:
					return []ui.Command{ui.Can("Show it", "o", func() { show(petWidget, i.pet.GetName()) })}
				}
				return nil
			},
			Empty: ui.Empty("No widgets", "A widget is a small live view an extension draws.", more)})
	})
	var trouble element.Node
	if pets.Err() != nil {
		trouble = ui.Status(ui.Failed, "The pets could not be read. "+link.Sentence(pets.Err()))
	}
	widget := find(all, want.key)
	return element.Fragment(
		element.Activity(want.key == "", component.Col(ui.Filling(component.Props{Gap: 1}), trouble, kit.Tab("list", list))),
		host(hostProps{want: want, widget: widget, listed: all, ready: ready, again: func(argument string) { ask(showing{want.key, argument, want.seq + 1}) },
			shut: here.Back, tell: func(said string) {
				l.Tell(link.Notice{Tone: link.Note, Title: "The widget closed", Body: said})
			}}))
})

func find(all []*extensionsv1.Widget, key string) *extensionsv1.Widget {
	if at := slices.IndexFunc(all, func(w *extensionsv1.Widget) bool { return keyOf(w) == key }); at >= 0 {
		return all[at]
	}
	return nil
}

func items(all []*extensionsv1.Widget, pets *petv1.ListResponse) []item {
	var rows []item
	for _, w := range all {
		rows = append(rows, item{widget: w})
	}
	for _, b := range pets.GetBroken() {
		rows = append(rows, item{broken: b})
	}
	for _, p := range pets.GetPets() {
		rows = append(rows, item{pet: p})
	}
	return rows
}

func itemRow(i item) ui.Row {
	switch {
	case i.widget != nil:
		from := i.widget.GetExtension()
		return ui.Row{Name: "/" + kit.Plain(i.widget.GetSpec().GetId()), About: kit.Plain(i.widget.GetSpec().GetHelp()), Status: kit.Plain(from)}
	case i.pet != nil:
		return ui.Row{Name: kit.Plain(cmp.Or(i.pet.GetTitle(), i.pet.GetName())), About: kit.Plain(i.pet.GetDescription())}
	}
	return ui.Row{State: ui.Failed, Name: kit.Plain(i.broken.GetName()), About: kit.Plain(i.broken.GetWhy()), Status: "Unusable"}
}

func itemDetail(i item) element.Node {
	var f kit.Facts
	switch {
	case i.widget != nil:
		spec := i.widget.GetSpec()
		f.Add("Shows", spec.GetHelp())
		f.Add("Command", strings.TrimSpace("/"+spec.GetId()+" "+spec.GetUsage()))
		keys := "It takes no keys"
		if spec.GetInput() && spec.GetMode() == protocolv1.Mode_MODE_MODAL {
			keys = "It takes every key while it shows"
		} else if spec.GetInput() {
			keys = "It takes the keys the window does not use"
		}
		f.Add("Keyboard", keys)
	case i.pet != nil:
		f.Add("What it is", i.pet.GetDescription())
		from := "You"
		if i.pet.GetHatched() {
			from = "Hatched here"
		} else if i.pet.GetDownloaded() {
			from = cmp.Or(i.pet.GetFrom(), "Downloaded")
		}
		f.Add("From", from)
		f.Add("Shown by", "/pet "+i.pet.GetName())
	default:
		f.Mark(ui.Failed, "Why it cannot be shown", i.broken.GetWhy())
	}
	return ui.Sheet(f...)
}
