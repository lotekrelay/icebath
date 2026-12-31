package compose

import (
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/lotekrelay/icebath-server/v2/pkg/pasted"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// A paste longer than either of these folds to a label.
const (
	foldLines = 8
	foldRunes = 1000
)

// writing is the draft as an event handler sees it: a change made earlier in the same event is there already.
type writing struct {
	chat  thread.Chat
	live  *state.RefObject[thread.Draft]
	aside state.Binding[map[string]thread.Draft]
	whole *state.RefObject[bool] // The edit under way replaces a label as a whole, so there is nothing to mend.
}

// seen is the draft of a conversation as it was drawn last.
type seen struct {
	talk  string
	draft thread.Draft
}

// useWriting gives the composer its draft. A draft that something else took the place of, such as a queued message that is edited or an
// older message that was recalled, waits aside and comes back once the field is empty again. It is kept on this computer meanwhile.
func useWriting(c *state.Ctx, chat thread.Chat) writing {
	now := chat.Draft.Get()
	w := writing{chat: chat, live: state.UseRef(c, now), aside: link.Keep(c, "chat.aside", map[string]thread.Draft{}), whole: state.UseRef(c, false)}
	last := state.UseRef(c, seen{talk(chat), now})
	state.UseLayoutEffect(c, func() state.Cleanup {
		was := last.Current
		w.live.Current, last.Current = now, seen{talk(chat), now}
		if was.talk == talk(chat) && plain(was.draft) && !was.draft.Empty() && !plain(now) {
			w.keep(was.draft)
			return nil
		}
		if waits, has := w.aside.Get()[talk(chat)]; has && plain(now) && now.Empty() {
			w.keep(thread.Draft{})
			w.set(waits)
		}
		return nil
	}, state.OnCommit)
	return w
}

// talk names the conversation a draft belongs to.
func talk(chat thread.Chat) string {
	if chat.ID == "" {
		return "new"
	}
	return chat.Profile + "/" + chat.ID
}

// plain reports whether a draft is a message of its own rather than a new text for one that was written before.
func plain(d thread.Draft) bool { return d.Edits == 0 && d.Queued == "" }

func (w writing) get() thread.Draft { return w.live.Current }

func (w writing) set(d thread.Draft) {
	w.live.Current = d
	w.chat.Draft.Set(d)
}

// keep puts a draft aside, or forgets the one that waits there when d is empty.
func (w writing) keep(d thread.Draft) {
	all := maps.Clone(w.aside.Get())
	if all == nil {
		all = map[string]thread.Draft{}
	}
	if all[talk(w.chat)] = d; d.Empty() {
		delete(all, talk(w.chat))
	}
	w.aside.Set(all)
}

// typed takes the text of the field after an edit. An edit that would break the label of a paste takes the whole label or none of it.
func (w writing) typed(text string) {
	d := w.get()
	if !w.whole.Current {
		text = mend(d.Text, text, d.Folds)
	}
	d.Text, d.Why = text, ""
	w.set(d)
}

// put writes text at the caret, in place of what is selected. A long one folds to a label.
func (w writing) put(text string) {
	text = pasted.Sanitize(text)
	if text == "" {
		return
	}
	if long(text) {
		d := w.get()
		label := pasted.Label(text, 1)
		for n := 2; strings.Contains(d.Text, label); n++ {
			label = pasted.Label(text, n)
		}
		folds := make([]thread.Fold, 0, len(d.Folds)+1)
		for _, f := range d.Folds {
			if f.Label != label {
				folds = append(folds, f)
			}
		}
		d.Folds = append(folds, thread.Fold{Label: label, Text: text})
		w.set(d)
		text = label
	}
	w.chat.Field.Current.Insert(text)
}

func long(text string) bool {
	return strings.Count(text, "\n") >= foldLines || utf8.RuneCountInString(text) > foldRunes
}

// swap puts text in place of the first old in the field.
func (w writing) swap(old, text string) bool {
	at := strings.Index(w.get().Text, old)
	if old == "" || at < 0 {
		return false
	}
	w.replace(at, at+len(old), text)
	return true
}

// replace puts text in place of a part of the field that holds its labels whole.
func (w writing) replace(from, to int, text string) {
	w.whole.Current = true
	defer func() { w.whole.Current = false }()
	w.chat.Field.Current.Replace(from, to, text)
}

// labelled is the label of a paste where it stands in the text.
type labelled struct {
	thread.Fold
	from, to int
}

// labels returns the labels in text.
func labels(text string, folds []thread.Fold) []labelled {
	var all []labelled
	for _, f := range folds {
		if at := strings.Index(text, f.Label); f.Label != "" && at >= 0 {
			all = append(all, labelled{f, at, at + len(f.Label)})
		}
	}
	return all
}

// under returns the label the caret stands in or beside.
func under(d thread.Draft, caret int) (labelled, bool) {
	for _, l := range labels(d.Text, d.Folds) {
		if l.from <= caret && caret <= l.to {
			return l, true
		}
	}
	return labelled{}, false
}

// mend returns the text after an edit from was to now with every label whole: text written inside a label goes behind it, and an edit
// that cuts a part of a label off takes all of it.
func mend(was, now string, folds []thread.Fold) string {
	from := 0
	for from < len(was) && from < len(now) && was[from] == now[from] {
		from++
	}
	end := 0
	for end < len(was)-from && end < len(now)-from && was[len(was)-1-end] == now[len(now)-1-end] {
		end++
	}
	to, put := len(was)-end, now[from:len(now)-end]
	start, stop := from, to
	for _, l := range labels(was, folds) {
		if strings.Contains(now, l.Label) || to < l.from || l.to < from {
			continue
		}
		if from == to {
			return was[:l.to] + put + was[l.to:]
		}
		start, stop = min(start, l.from), max(stop, l.to)
	}
	if start == from && stop == to {
		return now
	}
	return was[:start] + put + was[stop:]
}
