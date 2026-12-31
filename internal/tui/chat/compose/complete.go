package compose

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/slashmatch"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// How long the person pauses before the server is asked for completions, and for the rest of the line.
const (
	completeAfter = 60 * time.Millisecond
	suggestAfter  = 150 * time.Millisecond
)

// offer is one way to complete the word at the caret.
type offer struct{ text, shown, about, group string }

// answer is what the server offered for a word.
type answer struct {
	word   string
	from   int // Where the offers go in the word, in bytes.
	refs   bool
	offers []offer
}

// menu is the list of completions as it stands.
type menu struct {
	offers     []offer
	fresh      bool // The offers are for the text as it is.
	asking     bool // The server has not answered for the text as it is.
	refs       bool // They are references rather than commands.
	start, end int  // The bytes of the text an offer takes the place of.
	at         int  // The chosen offer, -1 for none.
	command    *slashv1.Command
	trouble    string
	choose     func(at int)
	close      func()
}

func (m menu) open() bool { return len(m.offers) > 0 }

// folder returns the folder the conversation works in.
func folder(chat thread.Chat) string {
	if chat.ID != "" {
		return chat.State().GetDirectory()
	}
	return chat.Start.Get().Directory
}

// useSlash reads the commands the server offers here.
func useSlash(c *state.Ctx, chat thread.Chat) []*slashv1.Command {
	in := folder(chat)
	all, _ := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*slashv1.Command, error) {
		listed, err := slashv1connect.NewSlashServiceClient(conn).List(ctx, &slashv1.ListRequest{Profile: chat.Profile, Surface: icebath.KindTUI, Folder: in})
		return listed.GetCommands(), err
	}, chat.Profile, in).On(c, "skills", "extensions").Value()
	return all
}

// commandOf returns the command a line starts with, and what stands behind its name.
func commandOf(all []*slashv1.Command, line string) (command *slashv1.Command, argument string, spaced bool) {
	name, ok := strings.CutPrefix(line, "/")
	if !ok {
		return nil, "", false
	}
	if at := strings.IndexAny(name, " \t\n"); at >= 0 {
		name, argument, spaced = name[:at], name[at+1:], true
	}
	plain := func(name string) string { return strings.ReplaceAll(strings.ToLower(name), "_", "-") }
	at := slices.IndexFunc(all, func(k *slashv1.Command) bool {
		return plain(k.GetName()) == plain(name) || slices.ContainsFunc(k.GetAliases(), func(alias string) bool { return plain(alias) == plain(name) })
	})
	if at < 0 {
		return nil, argument, spaced
	}
	return all[at], argument, spaced
}

// reference matches a reference that ends at the caret, with one that is still open in quotes.
var reference = regexp.MustCompile("(?:^|[\\s(\\[{])(@(?:[^\\s`\"']*|[a-z-]+:(?:`[^`\\n]*`?|\"[^\"\\n]*\"?|'[^'\\n]*'?)))$")

// words returns the command line and the reference that end at the caret, each empty when there is none.
func words(text string, caret int) (line, ref string) {
	if caret > len(text) {
		return "", ""
	}
	before := text[:caret]
	if strings.HasPrefix(before, "/") && !strings.Contains(before, "\n") {
		line = before
	}
	if found := reference.FindStringSubmatch(before); found != nil {
		ref = found[1]
	}
	return line, ref
}

// useMenu keeps the completions for what stands before the caret. quiet keeps the list closed, such as over a recalled message.
func useMenu(c *state.Ctx, chat thread.Chat, commands []*slashv1.Command, text string, caret int, quiet bool) menu {
	line, ref := words(text, caret)
	if quiet {
		line, ref = "", ""
	}
	in := folder(chat)
	asked := state.UseDebounce(c, line, completeAfter)
	slash := link.Load(c, func(ctx context.Context, conn link.Conn) (answer, error) {
		if asked == "" {
			return answer{}, nil
		}
		got, err := slashv1connect.NewSlashServiceClient(conn).Complete(ctx, &slashv1.CompleteRequest{Profile: chat.Profile, Line: asked, Session: chat.ID,
			Folder: in, Surface: icebath.KindTUI})
		a := answer{word: asked, from: bytesOf(asked, int(got.GetFrom()))}
		for _, o := range got.GetOffers() {
			a.offers = append(a.offers, offer{o.GetText(), o.GetShown(), o.GetAbout(), o.GetGroup()})
		}
		return a, err
	}, asked, chat.Profile, chat.ID, in)
	wanted := state.UseDebounce(c, ref, completeAfter)
	refs := link.Load(c, func(ctx context.Context, conn link.Conn) (answer, error) {
		if wanted == "" {
			return answer{}, nil
		}
		got, err := referencesv1connect.NewReferencesServiceClient(conn).Complete(ctx, &referencesv1.CompleteRequest{Profile: chat.Profile, SessionId: chat.ID,
			Word: wanted, Directory: in})
		a := answer{word: wanted, refs: true}
		for _, o := range got.GetOffers() {
			shown := o.GetDisplay()
			if shown == "" {
				shown = o.GetText()
			}
			a.offers = append(a.offers, offer{text: o.GetText(), shown: shown, about: o.GetMeta()})
		}
		return a, err
	}, wanted, chat.Profile, chat.ID, in)

	lastSlash, lastRefs := state.UseRef(c, answer{}), state.UseRef(c, answer{})
	m := menuOf(slash, lastSlash, line, caret)
	if ref != "" && !m.open() {
		if r := menuOf(refs, lastRefs, ref, caret); r.open() || line == "" {
			m = r
		}
	}
	command, _, spaced := commandOf(commands, line)

	// A command line always waits for its answer, and a message for the list it shows, which changes with a reference.
	m.asking = !m.fresh && m.trouble == "" && (line != "" || m.open())

	// A list the person closed stays closed for the word it was open on.
	closed, setClosed := state.UseState(c, "")
	here := fmt.Sprint(talk(chat), m.refs, m.start)
	if closed == here {
		m.offers, m.asking = nil, false
	}
	m.close = func() { setClosed(here) }
	gone := line == "" && ref == ""
	state.UseEffect(c, func() state.Cleanup {
		if gone {
			setClosed("")
		}
		return nil
	}, state.On(gone))

	type choice struct {
		on string
		at int
	}
	chosen, choose := state.UseState(c, choice{})
	on := here + line + ref
	m.choose = func(at int) { choose(choice{on, at}) }
	m.at = -1
	if m.open() {
		typed := text[m.start:min(m.end, len(text))]
		switch {
		case chosen.on == on:
			m.at = min(chosen.at, len(m.offers)-1)
		case slices.ContainsFunc(m.offers, func(o offer) bool { return strings.EqualFold(strings.TrimSpace(o.text), typed) }):
			// The word is whole already, so Enter goes on with the line.
		case m.refs || !spaced || typed != "" && command.GetArgumentMode() == slashmatch.ModeOptions:
			m.at = 0
		}
	}
	// The help is about the chosen command while the name is typed, and about the one in the line from then on.
	if m.command = command; m.at >= 0 && !m.refs && !spaced {
		m.command, _, _ = commandOf(commands, strings.TrimSpace(m.offers[m.at].text))
	}
	return m
}

// menuOf turns what a lookup answered into the list for word, which ends at the caret. The list of a moment ago stays while the next one is
// on its way, as far as it still fits what is typed.
func menuOf(got link.Data[answer], last *state.RefObject[answer], word string, caret int) menu {
	if word == "" {
		return menu{}
	}
	if now, has := got.Value(); has {
		last.Current = now
	}
	a := last.Current
	if got.Phase() == link.Broken {
		return menu{start: caret, end: caret, trouble: link.Sentence(got.Err())}
	}
	if a.word == "" || !strings.HasPrefix(word, a.word) {
		return menu{start: caret, end: caret}
	}
	start := caret - len(word)
	m := menu{fresh: a.word == word, refs: a.refs, start: start + a.from, end: caret}
	typed := strings.ToLower(strings.TrimPrefix(word[a.from:], "/"))
	for _, o := range a.offers {
		// An offer without a text only names what belongs here, which the line under the field says with the whole usage.
		if o.text != "" && (m.fresh || strings.Contains(strings.ToLower(o.text+" "+o.shown), typed)) {
			m.offers = append(m.offers, o)
		}
	}
	// A word that is written out needs no list that only repeats it.
	if len(m.offers) == 1 && strings.TrimSpace(m.offers[0].text) == strings.TrimSpace(word[a.from:]) {
		m.offers = nil
	}
	return m
}

// bytesOf turns a position in runes into one in bytes.
func bytesOf(text string, runes int) int {
	for at := range text {
		if runes == 0 {
			return at
		}
		runes--
	}
	return len(text)
}

// step returns the choice by offers further, around the ends.
func (m menu) step(by int) int {
	if m.at < 0 && by < 0 {
		return len(m.offers) - 1
	}
	return (m.at + by + len(m.offers)) % len(m.offers)
}

// take puts the offer at in the text and reports whether the line is complete with it.
func (m menu) take(field component.TextHandle, text string, at int) (whole bool) {
	o := m.offers[at]
	put := o.text
	if m.refs && !strings.HasSuffix(put, "/") && !strings.HasSuffix(put, ":") {
		put += " "
	}
	if strings.HasSuffix(put, " ") && strings.HasPrefix(text[m.end:], " ") {
		put = strings.TrimSuffix(put, " ")
	}
	field.Replace(m.start, m.end, put)
	if m.refs || m.end != len(text) {
		return false
	}
	return true
}

// complete reports whether nothing more can stand behind a command line, as far as the command's usage tells. A word the usage does not
// know leaves that open.
func complete(commands []*slashv1.Command, line string) bool {
	command, argument, _ := commandOf(commands, line)
	if command == nil {
		return false
	}
	words := strings.Fields(argument)
	if len(words) == 0 {
		return !command.GetArgumentRequired()
	}
	last := words[len(words)-1]
	known := slices.ContainsFunc(slashmatch.Next(command.GetUsage(), words[:len(words)-1]), func(s slashmatch.Slot) bool {
		return s.Hole != "" || strings.EqualFold(s.Word, last)
	})
	return known && len(slashmatch.Next(command.GetUsage(), words)) == 0
}

// named reports whether line is the name of a command that runs without an argument, and nothing else.
func named(commands []*slashv1.Command, line string) bool {
	command, argument, _ := commandOf(commands, line)
	return command != nil && !command.GetArgumentRequired() && strings.TrimSpace(argument) == ""
}

// bare reports whether line is a command that waits for its argument.
func bare(commands []*slashv1.Command, line string) bool {
	command, argument, _ := commandOf(commands, line)
	return command.GetArgumentRequired() && strings.TrimSpace(argument) == ""
}

type menuProps struct {
	menu menu
	low  bool
	take func(at int)
}

// rowEdge is what a row of the list has beside its text: the space at both ends, and the scroll bar.
const rowEdge = 4

func about(text string) element.Node {
	if text == "" {
		return nil
	}
	return ui.Quiet(text, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero})
}

// menuView lists the completions. It never takes the focus: the field keeps the keys and moves the choice.
var menuView = component.New(func(c *state.Ctx, p menuProps) element.Node {
	m := p.menu
	list := state.UseRef(c, component.ListHandle{})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if m.at >= 0 {
			list.Current.ScrollToItem(strconv.Itoa(m.at), style.AlignAuto)
		}
		return nil
	}, state.On(m.at, len(m.offers)))

	type row struct {
		offer
		at int
	}
	rows, wide, more := make([]row, len(m.offers)), 0, 0
	groups := map[string]bool{}
	for i, o := range m.offers {
		rows[i], wide, more = row{o, i}, max(wide, text.Width(o.shown)), max(more, text.Width(o.about))
		groups[o.group] = true
	}
	// The list is as wide as its longest row, and the names give way to what is said about them only when there is something to say.
	names, room := style.Style{FlexGrow: 1, FlexBasis: style.Zero}, wide+rowEdge
	if more > 0 {
		names, room = style.Style{Width: style.Cells(min(wide, 40)), MaxWidth: style.Full * 3 / 5, FlexShrink: style.Off}, min(wide, 40)+2+more+rowEdge
	}
	most := 10
	if p.low {
		most = 6
	}
	tall := len(rows)
	props := component.ListProps[row]{
		Ref: list, Label: "Completions", Items: rows, ItemKey: func(r row) string { return strconv.Itoa(r.at) }, ItemText: func(r row) string { return r.shown },
		Selected: state.Bind(strconv.Itoa(m.at), func(string) {}), OnActivate: func(e component.Entry[row]) { p.take(e.Item.at) },
		Render: func(e component.Entry[row]) element.Node {
			return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero},
				component.Text(e.Item.shown, ui.Line, names),
				about(e.Item.about))
		},
	}
	if len(groups) > 1 {
		props.Group = func(r row) string { return r.group }
		tall += len(groups)
	}
	props.Width, props.MaxWidth = style.Cells(room), style.Full
	props.TabIndex, props.Height, props.FlexShrink = -1, style.Cells(min(tall, most)), style.Off
	return component.List(props)
})

// help says what the chosen command takes and what the keys do.
func (m menu) help() string {
	switch {
	case m.refs && m.at < 0:
		return "Down chooses, Esc closes."
	case m.refs:
		return "Tab or Enter puts it in, Esc closes."
	case m.at < 0:
		return "Down chooses, Tab takes the first, Enter runs the line, Esc closes."
	}
	return "Tab takes it, Enter takes and runs it, Esc closes."
}

// useGhost asks the server for the rest of the line at the caret. It is empty while the person types.
func useGhost(c *state.Ctx, chat thread.Chat, text string, caret int, quiet bool) string {
	if caret != len(text) || quiet || strings.TrimSpace(text) == "" {
		text = ""
	}
	in := folder(chat)
	asked := state.UseDebounce(c, text, suggestAfter)
	// A line without a suggestion looks the same as one the server could not answer for, since nothing depends on it.
	got, _ := link.Load(c, func(ctx context.Context, conn link.Conn) (answer, error) {
		if asked == "" {
			return answer{}, nil
		}
		said, err := slashv1connect.NewSlashServiceClient(conn).Suggest(ctx, &slashv1.SuggestRequest{Profile: chat.Profile, Line: asked, Session: chat.ID,
			Folder: in, Surface: icebath.KindTUI})
		return answer{word: asked, offers: []offer{{text: said.GetSuffix()}}}, err
	}, asked, chat.Profile, chat.ID, in).Value()
	if text == "" || got.word != text {
		return ""
	}
	return got.offers[0].text
}
