package settingsform

import (
	"context"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// change is one save: the keys that are written together and what they get.
type change struct {
	profile string
	key     string // The setting it is about.
	title   string
	values  []icebath.SettingValue
	touches []touch // The settings it changes, and what each of them becomes.
	marked  bool    // The server names a change of one of them, or of the table that holds it, that needs the person's consent.
	refusal string  // What the server said as it refused the change without the person's consent.
	agreed  bool    // The person confirmed the server's words.
	typed   string  // The draft it saves, which goes once it is saved.
	drops   bool    // The draft goes as soon as the change is on its way.
	was     string  // The setting's value as the draft began.
	item    int     // The item of a list the draft replaces ([draft.item]).
}

// touch is a setting and the value a change gives it, as [Asks] takes it.
type touch struct {
	x     *configv1.Setting
	value any
}

// draft is what the person typed for a setting and has not saved.
type draft struct {
	text string
	was  string // The setting's value as they started, which tells a change made elsewhere.
	item int    // The item of a list it replaces, counted from 1. 0 adds one.
}

// verdict is how the last save of a setting went.
type verdict struct {
	bad  bool
	text string
}

// notes is what a form remembers beside what the server lists.
type notes struct {
	drafts   map[string]draft
	verdicts map[string]verdict
	fresh    map[string]*configv1.Setting // What saves read back, until the next listing arrives.
	waiting  []*change                    // Saves that have not started, in order.
	going    *change                      // The save under way.
	asks     []*asking                    // What the person is asked next, in order.
	asked    *asking                      // What they are asked now, until they say yes.
	saves    int                          // Counts the saves the server took.
	shown    bool                         // The form is on screen.
}

// saving returns the newest value on its way for key.
func (n notes) saving(key string) (any, bool) {
	for i := len(n.waiting) - 1; i >= 0; i-- {
		if n.waiting[i].key == key {
			return n.waiting[i].values[0].Value, true
		}
	}
	if n.going != nil && n.going.key == key {
		return n.going.values[0].Value, true
	}
	return nil, false
}

// with returns a copy of m with value under key.
func with[T any](m map[string]T, key string, value T) map[string]T {
	next := maps.Clone(m)
	if next == nil {
		next = map[string]T{}
	}
	next[key] = value
	return next
}

// without returns a copy of m that lacks key.
func without[T any](m map[string]T, key string) map[string]T {
	next := maps.Clone(m)
	delete(next, key)
	return next
}

// book keeps the drafts of a form and saves its settings one after another, so two quick changes never overtake each other.
type book struct {
	*state.Store[notes]
	profile string
	begin   func()                                          // Starts saving what waits.
	asks    func(x *configv1.Setting, v any) *link.Question // What the page asks first ([Asks]), nil for nothing.
}

// useNotes is a hook that gives a form what it remembers. The notes of a profile are left behind when the window works elsewhere, so
// nothing that was typed for one profile is ever saved in another.
func useNotes(c *state.Ctx) *state.Store[notes] {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	return state.UseMemo(c, func() *state.Store[notes] { return state.NewStore(notes{}) }, state.On(l, here.Join, here.Profile))
}

// useBook is a hook that gives a form its book.
func useBook(c *state.Ctx, store *state.Store[notes], reload func()) book {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	save := link.Do(c, link.Act[*state.Store[notes]]{Name: "Save settings", Inline: true, Done: func(*state.Store[notes], link.Outcome) { reload() },
		Call: func(ctx context.Context, conn link.Conn, store *state.Store[notes]) (link.Outcome, error) {
			return link.Outcome{}, drain(ctx, conn, l, store)
		}})
	agree := link.Do(c, link.Act[*asking]{Name: "Change a setting", Inline: true,
		Ask: func(a *asking) *link.Question {
			if !a.told {
				return nil // Whether it needs a question is the server's to say.
			}
			return a.question
		},
		Call: func(ctx context.Context, conn link.Conn, a *asking) (link.Outcome, error) {
			if !link.Consented(ctx) {
				if q := a.settle(ctx, conn); q != nil {
					return link.Outcome{Ask: q}, nil
				}
			}
			store.Update(func(n notes) notes { n.asked = nil; return n })
			a.yes()
			return link.Outcome{}, nil
		}})
	b := book{Store: store, profile: here.Profile, begin: func() { save.Run(store) }, asks: state.Use(c, Asks)}

	state.UseLayoutEffect(c, func() state.Cleanup {
		store.Update(func(n notes) notes { n.shown = true; return n })
		return func() { store.Update(func(n notes) notes { n.shown = false; return n }) }
	}, state.On(store))
	now := state.Use(c, store)
	state.UseEffect(c, func() state.Cleanup {
		if len(now.waiting) > 0 && !save.Pending() {
			b.begin()
		}
		return nil
	}, state.On(len(now.waiting), save.Pending()))
	state.UseEffect(c, func() state.Cleanup {
		if no := now.asked; no != nil && !agree.Pending() {
			// The person said no. What the server has shows again, also in a field.
			store.Update(func(n notes) notes {
				n.asked = nil
				if no.ch != nil {
					n.drafts, n.verdicts = without(n.drafts, no.ch.key), without(n.verdicts, no.ch.key)
				}
				return n
			})
		}
		if len(now.asks) > 0 && !agree.Pending() {
			next := now.asks[0]
			store.Update(func(n notes) notes {
				if n.asks = n.asks[1:]; !next.refused {
					n.asked = next
				}
				return n
			})
			if next.refused {
				b.save(next.ch) // It was free as far as the listing said.
			} else {
				agree.Run(next)
			}
		}
		return nil
	}, state.On(len(now.asks), now.asked, agree.Pending()))
	return b
}

// page returns what the page asks before a change, nil for nothing.
func (b book) page(ch *change) *link.Question {
	if b.asks == nil {
		return nil
	}
	var q *link.Question
	for _, t := range ch.touches {
		if one := b.asks(t.x, t.value); one != nil {
			q = joined(q, *one)
		}
	}
	return q
}

// joined returns q with what another question says under it, and the other one alone when q is nil.
func joined(q *link.Question, other link.Question) *link.Question {
	if q == nil {
		return &other
	}
	both := *q
	both.Text, both.Danger = both.Text+"\n"+other.Text, both.Danger || other.Danger
	return &both
}

// asks returns the question of a change in the server's words.
func (ch *change) asks(text string) *link.Question {
	return &link.Question{Title: ch.yes() + ": " + ch.title + "?", Text: text, Yes: ch.yes(), Danger: true}
}

// yes names the answer that makes the change.
func (ch *change) yes() string {
	switch value := ch.values[0].Value.(type) {
	case nil:
		return "Back to the default"
	case bool:
		if value {
			return "Turn on"
		}
		return "Turn off"
	}
	return "Change it"
}

// save is the one way to a changed setting. It writes a change once the person confirmed what there is to confirm.
func (b book) save(ch *change) {
	ch.profile = b.profile
	page := b.page(ch)
	switch {
	case ch.refusal != "":
		b.ask(&asking{question: ch.asks(ch.refusal), told: true, ch: ch, yes: func() { ch.agreed = true; b.queue(ch) }})
	case page != nil || ch.marked:
		b.ask(&asking{page: page, ch: ch, yes: func() { b.queue(ch) }})
	default:
		b.queue(ch)
	}
}

// remove writes a change that takes something away, which the person confirms in any case: in the server's words where it has some, and
// otherwise in those of q, with what the page asks under them.
func (b book) remove(ch *change, q link.Question) {
	ch.profile = b.profile
	b.ask(&asking{question: &q, page: b.page(ch), ch: ch, yes: func() { b.queue(ch) }})
}

// asking is something the person confirms before it happens.
type asking struct {
	ch       *change
	question *link.Question // Asked in any case. Nil for a change that may need no question.
	page     *link.Question // What the page asks about the change.
	yes      func()
	told     bool // question has the server's words.
	refused  bool // The server refused ch without the person's consent.
}

// settle returns the question about a change, nil for one that needs none. The server decides whether it needs the person's consent, by a
// dozen rules of its own, and its words win over the page's. A value it refuses anyway is not worth a question.
func (a *asking) settle(ctx context.Context, conn link.Conn) *link.Question {
	words, bad := a.ch.needs(ctx, conn)
	switch {
	case words != "":
		a.ch.agreed = true // It is sent once the person says yes.
		q := a.ch.asks(words)
		if a.question != nil {
			q.Title, q.Yes = a.question.Title, a.question.Yes
		}
		return q
	case bad && a.question == nil:
		return nil
	case a.page != nil:
		return joined(a.question, *a.page)
	}
	return a.question
}

// needs asks the server whether a change needs the person's consent and returns its words. bad says that it would refuse the change for
// another reason.
func (ch *change) needs(ctx context.Context, conn link.Conn) (words string, bad bool) {
	for _, v := range ch.values {
		value, err := icebath.EncodeValue(v.Value)
		if err != nil {
			return "", true
		}
		said, err := configv1connect.NewConfigServiceClient(conn).Validate(ctx, &configv1.ValidateRequest{Profile: ch.profile, Key: v.Key, Tag: v.Tag,
			Input: &configv1.ValidateRequest_Value{Value: value}})
		switch {
		case err != nil || said.GetProblem() == "":
		case said.GetRefusal() == icebath.DetailConfigConsent:
			words = strings.TrimSpace(words + "\n" + said.GetProblem())
		case v.Value != nil:
			return "", true
		}
	}
	return words, false
}

func (b book) ask(a *asking) {
	b.Update(func(n notes) notes { n.asks = append(slices.Clip(n.asks), a); return n })
}

func (b book) queue(ch *change) {
	b.Update(func(n notes) notes {
		if ch.drops {
			n.drafts, n.verdicts = without(n.drafts, ch.key), without(n.verdicts, ch.key)
		}
		n.waiting = append(slices.Clip(n.waiting), ch)
		return n
	})
	b.begin()
}

// write keeps what the person typed for a setting.
func (b book) write(x *configv1.Setting, text string) {
	b.Update(func(n notes) notes {
		d, going := n.drafts[x.GetKey()]
		if !going {
			d.was = x.GetValue()
		}
		d.text = text
		n.drafts = with(n.drafts, x.GetKey(), d)
		return n
	})
}

// drop forgets what the person typed for a setting, with what the server said about it.
func (b book) drop(key string) {
	b.Update(func(n notes) notes {
		n.drafts, n.verdicts = without(n.drafts, key), without(n.verdicts, key)
		return n
	})
}

// took counts a save and keeps the settings it read back.
func (n notes) took(settings ...*configv1.Setting) notes {
	n.saves++
	for _, x := range settings {
		n.fresh = with(n.fresh, x.GetKey(), x)
	}
	return n
}

// drain saves what waits, one change after another, until nothing waits.
func drain(ctx context.Context, conn link.Conn, l *link.Link, store *state.Store[notes]) error {
	for {
		var ch *change
		store.Update(func(n notes) notes {
			if ch, n.going = nil, nil; len(n.waiting) > 0 {
				ch = n.waiting[0]
				n.going, n.waiting = ch, n.waiting[1:]
			}
			return n
		})
		if ch == nil {
			return nil
		}
		saved, err := send(ctx, conn, ch)
		refusal, _ := icebath.RefusalOf(err)
		asks := err != nil && refusal.Marked(icebath.DetailConfigConsent) && !ch.agreed
		now := store.Update(func(n notes) notes {
			n.going = nil
			switch {
			case asks:
				again := *ch
				again.refusal = refusal.Message
				n.asks = append(slices.Clip(n.asks), &asking{ch: &again, refused: true})
			case err != nil:
				n.verdicts = with(n.verdicts, ch.key, verdict{bad: true, text: link.Sentence(err)})
				if _, newer := n.drafts[ch.key]; !newer && ch.typed != "" {
					n.drafts = with(n.drafts, ch.key, draft{text: ch.typed, was: ch.was, item: ch.item})
				}
			default:
				n.verdicts = with(n.verdicts, ch.key, verdict{text: saved.GetNote()})
				if d, kept := n.drafts[ch.key]; kept && d.text == ch.typed {
					n.drafts = without(n.drafts, ch.key)
				}
				n = n.took(saved.GetSettings()...)
			}
			return n
		})
		if err != nil && !asks && !now.shown {
			l.Tell(link.Notice{ID: "setting:" + ch.key, Tone: link.Broke, Title: ch.title + " was not saved", Body: link.Sentence(err)})
		}
	}
}

// send writes the values of a change in one call: all of them are saved, or none.
func send(ctx context.Context, conn link.Conn, ch *change) (*configv1.SetAllResponse, error) {
	request := &configv1.SetAllRequest{Profile: ch.profile, Consented: ch.agreed}
	for _, v := range ch.values {
		value, err := icebath.EncodeValue(v.Value)
		if err != nil {
			return nil, err
		}
		request.Values = append(request.Values, &configv1.KeyValue{Key: v.Key, Value: value, Tag: v.Tag})
	}
	return configv1connect.NewConfigServiceClient(conn).SetAll(ctx, request)
}
