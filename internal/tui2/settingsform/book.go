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

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
)

// change is one save: the keys that are written together and what they get.
type change struct {
	profile string
	key     string // The setting it is about.
	title   string
	values  []icebath.SettingValue
	touches []touch // The settings it changes, and what each of them becomes.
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
			if a.ch != nil {
				return nil
			}
			return &a.question
		},
		Call: func(ctx context.Context, conn link.Conn, a *asking) (link.Outcome, error) {
			if a.ch != nil && !link.Consented(ctx) {
				if q := a.settle(ctx, conn); q != nil {
					return link.Outcome{Ask: q}, nil
				}
			}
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
		if len(now.asks) > 0 && !agree.Pending() {
			next := now.asks[0]
			store.Update(func(n notes) notes { n.asks = n.asks[1:]; return n })
			if next.refused {
				b.save(next.ch) // It was free as far as the listing said.
			} else {
				agree.Run(next)
			}
		}
		return nil
	}, state.On(len(now.asks), agree.Pending()))
	return b
}

// consent returns what the server wants confirmed before a setting gets a value, and empty for nothing. It is the one place that decides
// which changes ask in the server's words. The server decides too: a save it refuses for this reason asks with the words of the refusal.
func consent(x *configv1.Setting, value any) string {
	if on, _ := value.(bool); on {
		return x.GetConsent()
	}
	return ""
}

// question returns what the person confirms before a change is made, nil for nothing, and whether the words are the server's.
func (b book) question(ch *change) (q *link.Question, server bool) {
	texts := []string{}
	if ch.refusal != "" {
		texts = append(texts, ch.refusal)
	} else {
		for _, t := range ch.touches {
			if text := consent(t.x, t.value); text != "" {
				texts = append(texts, text)
			}
		}
	}
	if len(texts) > 0 {
		return ch.asks(strings.Join(texts, "\n")), true
	}
	if b.asks == nil {
		return nil, false
	}
	for _, t := range ch.touches {
		one := b.asks(t.x, t.value)
		switch {
		case one == nil:
		case q == nil:
			first := *one
			q = &first
		default:
			q.Text, q.Danger = q.Text+"\n"+one.Text, q.Danger || one.Danger
		}
	}
	return q, false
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
	q, server := b.question(ch)
	switch {
	case q == nil || ch.agreed:
		b.queue(ch)
	case server:
		b.confirm(*q, func() { ch.agreed = true; b.queue(ch) })
	default:
		b.ask(&asking{question: *q, ch: ch, yes: func() { b.queue(ch) }})
	}
}

// remove writes a change that takes something away, which the person confirms whether or not anything else asks. What else there is to
// confirm goes into the same question.
func (b book) remove(ch *change, q link.Question) {
	ch.profile = b.profile
	more, server := b.question(ch)
	if more != nil {
		q.Text += "\n" + more.Text
	}
	b.confirm(q, func() { ch.agreed = server; b.queue(ch) })
}

// asking is something the person confirms before it happens.
type asking struct {
	question link.Question
	yes      func()
	ch       *change // The change a page asks about, nil for a question that stands as it is.
	refused  bool    // The server refused ch without the person's consent.
}

// settle returns the question about a change a page asks about. The server's words win where it wants the change confirmed too. It is nil
// for a value the server refuses anyway, which is not worth a question.
func (a *asking) settle(ctx context.Context, conn link.Conn) *link.Question {
	for _, v := range a.ch.values {
		value, err := icebath.EncodeValue(v.Value)
		if err != nil {
			return nil
		}
		said, err := configv1connect.NewConfigServiceClient(conn).Validate(ctx, &configv1.ValidateRequest{Profile: a.ch.profile, Key: v.Key, Tag: v.Tag,
			Input: &configv1.ValidateRequest_Value{Value: value}})
		switch {
		case err != nil || said.GetProblem() == "":
		case said.GetRefusal() == icebath.DetailConfigConsent:
			a.ch.agreed = true // Only once the person says yes is it sent.
			return a.ch.asks(said.GetProblem())
		case v.Value != nil:
			return nil
		}
	}
	return &a.question
}

// confirm runs yes once the person agreed to a question.
func (b book) confirm(q link.Question, yes func()) { b.ask(&asking{question: q, yes: yes}) }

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
