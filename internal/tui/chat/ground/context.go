package ground

import (
	"cmp"
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// newPrompt is the argument of the context panel that shows the prompt of a new conversation while another one goes on.
const newPrompt = "prompt"

var contextView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	if chat.ID == "" || chat.About == newPrompt {
		return promptSize()
	}
	return contextFill()
})

// contextFill shows how full the context window is and what fills it.
var contextFill = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	now, changes := chat.State(), useStart(c, chat.Profile)
	view := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.ContextViewResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).ContextView(ctx, &agentv1.ContextViewRequest{SessionId: chat.ID, Profile: chat.Profile, All: true})
	}, chat.ID, chat.Profile), now.GetContextUsed(), now.GetCompressions(), now.GetModel(), now.GetDirectory(), chat.Busy(), changes)
	focus, setFocus := state.UseState(c, "")
	field := state.UseRef(c, component.TextHandle{})
	summarize := func(more string) {
		line := "/compress"
		if words := strings.TrimSpace(focus + " " + more); words != "" {
			line += " " + words
		}
		chat.Say(line)
		if more == "" {
			setFocus("")
		}
	}
	run, look := ui.Can("Summarize now", "s", func() { summarize("") }), ui.Can("Preview", "p", func() { summarize("--preview") })
	run.Description, look.Description = "Older messages become a summary, which frees context.", "The conversation says what a summary would free. Nothing changes."
	run.Disabled, look.Disabled = !chat.Mine(), !chat.Mine()
	fresh := ui.Can("New prompt", "n", func() { chat.Show(thread.Context, newPrompt) })
	fresh.Description = "How large the prompt of a new conversation in this folder is, part by part."
	ui.UseCommands(c, run, look, fresh, ui.Can("Focus of the summary", "f", func() { field.Current.Focus() }))
	return ui.Page(nil,
		component.Col(component.Props{Style: ui.Fill}, ui.Show(view, func(v *agentv1.ContextViewResponse) element.Node {
			return sheet("Context", fullness(v), parts(partsProps{v, words}), group("Summary", summaryFacts(words, v, now, changes)...),
				group("Prompt cache", cacheFacts(words, now)), contextFiles(words, readFiles(v)), costs(words, v))
		})),
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off, FlexWrap: style.On, AlignItems: style.Center},
			component.Input(component.InputProps{TextField: component.TextField{Ref: field, Placeholder: "Keep in the summary", OnSubmit: func(string) { summarize("") },
				Field: component.Field[string]{Props: component.Props{Role: "textbox", FlexGrow: 1, MinWidth: 24, MaxWidth: 60, Tooltip: "Focus of the summary"}, Value: state.Bind(focus, setFocus)}}}),
			foot(run, look, fresh)))
})

// toneOf returns the tone of a context window that is percent full.
func toneOf(percent int32) style.Tone {
	switch {
	case percent >= 90:
		return style.Danger
	case percent >= 75:
		return style.Warning
	}
	return style.Primary
}

// fullness says how full the window is, how the number came about and where the limit is from.
func fullness(v *agentv1.ContextViewResponse) element.Node { return fullnessView(v) }

var fullnessView = component.New(func(c *state.Ctx, v *agentv1.ContextViewResponse) element.Node {
	words := link.Words(c)
	about := ""
	if v.GetEstimated() {
		about = "About "
	}
	used := about + words.Number(v.GetUsed()) + " tokens"
	var bar element.Node
	if v.GetMax() > 0 {
		used = about + words.Number(v.GetUsed()) + " of " + words.Number(v.GetMax()) + " tokens, " + shareOf(words, v.GetUsed(), v.GetMax()) + " full"
		bar = component.Progress(component.ProgressProps{Value: float64(v.GetUsed()), Max: float64(v.GetMax()), Props: component.Props{Tooltip: "Context window", Style: style.Style{Surface: style.Surface{Tone: toneOf(v.GetPercent())}}}})
	}
	from := map[string]string{"provider_usage": "Counted by the provider at the last reply.",
		"provider_usage_plus_estimate": "Counted by the provider at the last reply, with an estimate for what came after.",
		"local_estimate":               "Estimated by icebath. The provider has not counted this conversation."}[v.GetSource()]
	limit := map[string]string{"pinned": "The limit is pinned by your settings.",
		"fallback": "The provider publishes no limit for this model, so icebath assumes this one."}[v.GetWindowMarker()]
	switch {
	case v.GetMax() == 0:
		limit = "The limit of this model is not known."
	case limit == "":
		limit = "The limit is the model's own."
	}
	return component.Col(component.Props{FlexShrink: style.Off}, bar, component.Text(used), ui.Quiet(strings.TrimSpace(from+" "+limit), ui.Prose))
})

type partsProps struct {
	view  *agentv1.ContextViewResponse
	words *lang.Language
}

// parts shows each part of the context with its bar, its tokens and its share of the window.
var parts = component.New(func(c *state.Ctx, p partsProps) element.Node {
	v, words := p.view, p.words
	whole := v.GetMax()
	title := "What fills it"
	if whole == 0 {
		whole, title = v.GetEstimatedTotal(), "What fills it, as shares of what is in use"
	}
	var all []element.Node
	most := int64(1)
	for _, part := range v.GetCategories() {
		most = max(most, part.GetTokens())
	}
	for _, part := range v.GetCategories() {
		all = append(all, partLine(words, part.GetLabel(), part.GetTokens(), most, whole))
	}
	if len(all) == 0 {
		return nil
	}
	all = append(all, partLine(words, "Together", v.GetEstimatedTotal(), 0, whole))
	if free := v.GetMax() - v.GetEstimatedTotal(); v.GetMax() > 0 {
		all = append(all, partLine(words, "Free", max(free, 0), 0, whole))
	}
	if apart := v.GetUsed() - v.GetEstimatedTotal(); max(apart, -apart) > v.GetEstimatedTotal()/20 {
		all = append(all, ui.Quiet("icebath weighs the parts itself, so together they differ from the "+words.Number(v.GetUsed())+" tokens above.", ui.Prose))
	}
	return group(title, all...)
})

// partLine is a line of a breakdown. The bar compares it with the largest part, and most 0 leaves it out.
func partLine(words *lang.Language, label string, tokens, most, whole int64) element.Node {
	bar := element.Node(component.Box(component.Props{Style: ui.Fill}))
	if most > 0 {
		bar = component.Progress(component.ProgressProps{Value: float64(tokens), Max: float64(most), Props: component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}})
	}
	share := ""
	if whole > 0 {
		share = shareOf(words, tokens, whole)
	}
	return component.Row(component.Props{Key: label, Gap: 1, FlexShrink: style.Off}, component.Text(label, ui.Line, style.Style{Width: 16, FlexShrink: style.Off}), bar,
		number(words.Number(tokens), 9), number(share, 5))
}

// number writes a number at the end of a column.
func number(text string, width int) element.Node {
	return ui.Quiet(text, style.Style{Width: style.Cells(width), FlexShrink: style.Off, TextAlign: style.End, TextWrap: style.WrapNone})
}

func shareOf(words *lang.Language, part, whole int64) string {
	percent := float64(part) / float64(whole) * 100
	if part > 0 && percent < 1 {
		return "<1%"
	}
	return words.Number(int64(percent+0.5)) + "%"
}

// file is a file that belongs into the prompt, and what became of it.
type file struct {
	label, path, status string
	chars, tokens       int64
}

func readFiles(v *agentv1.ContextViewResponse) []file {
	all := make([]file, len(v.GetContextFiles()))
	for i, f := range v.GetContextFiles() {
		all[i] = file{f.GetLabel(), f.GetPath(), f.GetStatus(), f.GetChars(), f.GetTokens()}
	}
	return all
}

// fates says in words what became of a context file, by the status the server gives it.
var fates = map[string]string{"loaded": "read whole", "truncated": "cut, it is longer than the limit", "flagged": "read, but it may try to steer the agent, so look at it",
	"shadowed": "left out, another file comes before it", "blocked": "left out, it tries to steer the agent", "empty": "empty", "unreadable": "could not be read",
	"skipped": "left out, it is outside the project or protected"}

// contextFiles lists the files the prompt is made with: their size, and whether they were read, cut or left out.
func contextFiles(words *lang.Language, all []file) element.Node {
	if len(all) == 0 {
		return group("Context files", ui.Quiet("None. An AGENTS.md in the folder tells the agent about the project.", ui.Prose))
	}
	rows := make([]element.Node, len(all))
	for i, f := range all {
		mark := map[string]ui.State{"loaded": ui.Good, "truncated": ui.Attention, "flagged": ui.Attention, "blocked": ui.Failed, "unreadable": ui.Failed}[f.status]
		if mark == ui.Plain {
			mark = ui.Off
		}
		size := ""
		if f.chars > 0 {
			size = words.Number(f.tokens) + " tokens, " + words.Number(f.chars) + " characters, "
		}
		rows[i] = component.Row(component.Props{Key: f.path + f.label, Gap: 1, FlexShrink: style.Off}, ui.Mark(mark), component.Col(component.Props{Style: ui.Fill},
			component.Text(f.label, ui.Line), ui.Quiet(f.path, ui.Line), ui.Quiet(size+cmp.Or(fates[f.status], f.status), ui.Prose)))
	}
	return group("Context files", rows...)
}

// costs shows what each group of tools and each skill takes, the largest first.
func costs(words *lang.Language, v *agentv1.ContextViewResponse) element.Node {
	whole := max(cmp.Or(v.GetMax(), v.GetEstimatedTotal()), 1)
	type cost struct {
		name  string
		takes int64
	}
	var tools, skills []cost
	for _, t := range v.GetToolsets() {
		tools = append(tools, cost{t.GetToolset() + ", " + count(words, int64(t.GetTools()), "tool", "tools"), t.GetSchemaTokens()})
	}
	for _, s := range v.GetSkills() {
		skills = append(skills, cost{s.GetName(), s.GetIndexTokens() + s.GetSkillTokens()})
	}
	list := func(title string, all []cost) element.Node {
		if len(all) == 0 {
			return nil
		}
		slices.SortStableFunc(all, func(a, b cost) int { return cmp.Compare(b.takes, a.takes) })
		rows := make([]element.Node, len(all))
		for i, one := range all {
			rows[i] = component.Row(component.Props{Key: one.name, Gap: 1, FlexShrink: style.Off}, component.Text(one.name, ui.Line, ui.Fill), number(words.Number(one.takes), 9), number(shareOf(words, one.takes, whole), 5))
		}
		return group(title, rows...)
	}
	return element.Fragment(list("Tools", tools), list("Skills", skills))
}

// summaryFacts says when the conversation is summarized, in the server's own words.
func summaryFacts(words *lang.Language, v *agentv1.ContextViewResponse, now *agentv1.State, changes int) []element.Node {
	lines := thresholds(v.GetText())
	if len(lines) == 0 {
		lines = []string{"Summaries so far: " + words.Number(now.GetCompressions())}
	}
	all := make([]element.Node, len(lines))
	for i, line := range lines {
		all[i] = component.Text(line, ui.Prose)
	}
	if at := startsAt.FindStringSubmatch(strings.Join(lines, "\n")); at != nil {
		all = append(all, startNote(startProps{at[1], changes}))
	}
	return all
}

// startKey is the setting that says how full the window is when a summary starts.
const startKey = "context.compression.threshold"

// startsAt finds how full the window has to be in the text of /context, since the response has no field for it.
var startsAt = regexp.MustCompile(`[Cc]ompaction threshold: .*\((\d+)%\)`)

type startProps struct {
	reported string // How full the window is in percent when a summary starts, as the server reports it.
	changes  int    // Counts the changes of the setting.
}

// startNote says why a summary starts at another point than the setting says, and leads to the setting. It draws nothing while both agree.
var startNote = component.New(func(c *state.Ctx, p startProps) element.Node {
	chat, nav := state.Use(c, thread.Current), state.Use(c, shell.Current)
	setting := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.Setting, error) {
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: startKey, Profile: chat.Profile})
		return got.GetSetting(), err
	}, chat.Profile), p.changes)
	change := ui.Can("The setting", "t", func() { nav.Setting(startKey) })
	change.Description = "Opens the setting that says when a summary starts."
	s, _ := setting.Value()
	said, err := strconv.ParseFloat(strings.TrimSuffix(s.GetInput(), "%"), 64)
	now, _ := strconv.ParseFloat(p.reported, 64)
	differs := err == nil && math.Abs(said-now) >= 1
	_, open := nav.Registry().Area(startKey)
	change.Disabled = !open || !differs
	ui.UseCommands(c, change)
	if setting.Phase() == link.Broken {
		return ui.Status(ui.Failed, link.Sentence(setting.Err()))
	}
	if !differs {
		return nil
	}
	why := "."
	if now > said {
		why = ". The server starts later for this model and its window."
	}
	return component.Col(component.Props{FlexShrink: style.Off, AlignItems: style.Start},
		ui.Quiet("The setting \""+s.GetTitle()+"\" says "+s.GetShown()+", and this conversation starts at "+p.reported+"%"+why, ui.Prose), ui.Button(change, false))
})

// useStart is a hook that counts the changes of the setting that says when a summary starts, whoever makes them.
func useStart(c *state.Ctx, profile string) int {
	changes := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		n := 0
		return w.FollowSettings(ctx, profile, []string{startKey}, func([]icebath.Change) { n++; emit(n) }, opts)
	}, profile)
	n, _ := changes.Value()
	return n
}

// thresholds returns what the text of /context says about summaries, since the response has no field for it: the paragraph after the bar
// and the room left. A conversation without it has an empty one there.
func thresholds(text string) []string {
	paragraphs := strings.Split(text, "\n\n")
	for i, p := range paragraphs[:max(len(paragraphs)-2, 0)] {
		if p != "" && strings.Trim(p, "█░") == "" {
			if about := paragraphs[i+2]; !strings.HasPrefix(about, "\n") {
				return strings.Split(strings.ReplaceAll(about, "**", ""), "\n")
			}
		}
	}
	return nil
}

// cacheFacts says what the provider keeps of the prompt, and until when.
func cacheFacts(words *lang.Language, now *agentv1.State) element.Node {
	cache := now.GetPromptCache()
	if cache == nil {
		return ui.Quiet("The provider has not cached the prompt of this conversation.", ui.Prose)
	}
	var facts []ui.Fact
	if now := map[string]string{"live": "Kept", "cold": "Expired"}[cache.GetState()]; now != "" {
		facts = append(facts, ui.Fact{Label: "Now", Value: now, State: map[string]ui.State{"live": ui.Good, "cold": ui.Off}[cache.GetState()]})
	}
	if now.GetCacheHit() > 0 {
		facts = append(facts, ui.Fact{Label: "Served from it", Value: words.Number(now.GetCacheHit()) + "% of the prompt tokens"})
	}
	at := func(label string, when time.Time, set bool) {
		if set {
			facts = append(facts, ui.Fact{Label: label, Value: words.Clock(when.Local())})
		}
	}
	at("Kept at least until", cache.GetGuaranteedUntil().AsTime(), cache.GetGuaranteedUntil() != nil)
	at("Probably until", cache.GetEstimatedUntil().AsTime(), cache.GetEstimatedUntil() != nil)
	if cache.GetTier() != "" {
		sure := ui.Fact{Label: "Lifetime", Value: cache.GetTier()}
		if how := map[string]string{"proven": "The provider's answers show it.", "declared": "The provider promises it.", "assumed": "The provider does not say, so this is an estimate."}[cache.GetConfidence()]; how != "" {
			sure.Notes = []string{how}
		}
		facts = append(facts, sure)
	}
	if cache.GetWarmingOff() {
		facts = append(facts, ui.Fact{Label: "Kept warm", Value: "Off", State: ui.Off, Notes: []string{"Two attempts to keep it missed."}})
	}
	if len(facts) == 0 {
		return ui.Quiet("How long the provider keeps the prompt is not known.", ui.Prose)
	}
	return ui.Sheet(facts...)
}

// promptSize shows how large the prompt of a new conversation in the chosen folder is.
var promptSize = component.View(func(c *state.Ctx) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	folder := chat.Start.Get().Directory
	if chat.ID != "" {
		folder = chat.State().GetDirectory()
	}
	size := link.Load(c, func(ctx context.Context, conn link.Conn) (*promptv1.SizeResponse, error) {
		return promptv1connect.NewPromptServiceClient(conn).Size(ctx, &promptv1.SizeRequest{Directory: folder})
	}, folder, chat.Profile)
	return ui.Show(size, func(s *promptv1.SizeResponse) element.Node {
		whole := s.GetBytes() + s.GetToolBytes()
		most := int64(1)
		for _, part := range s.GetSections() {
			most = max(most, part.GetBytes())
		}
		for _, set := range s.GetToolsets() {
			most = max(most, set.GetBytes())
		}
		line := func(label string, bytes, most int64) element.Node { return sizeLine(words, label, bytes, most, whole) }
		var sections, tools, tiers []element.Node
		for _, part := range s.GetSections() {
			sections = append(sections, line(plainName(part.GetName()), part.GetBytes(), most))
		}
		for _, set := range s.GetToolsets() {
			tools = append(tools, line(set.GetName()+" "+words.Number(set.GetTools()), set.GetBytes(), most))
		}
		for _, tier := range s.GetTiers() {
			tiers = append(tiers, line(plainName(tier.GetName()), tier.GetBytes(), 0))
		}
		files := make([]file, len(s.GetContextFiles()))
		for i, f := range s.GetContextFiles() {
			files[i] = file{f.GetLabel(), f.GetPath(), f.GetStatus(), f.GetChars(), f.GetTokens()}
		}
		return sheet("Context",
			component.Col(component.Props{FlexShrink: style.Off},
				component.Text("A new conversation here starts with "+words.Size(float64(whole))+" before your first message."),
				ui.Quiet(words.Size(float64(s.GetBytes()))+" of instructions and "+words.Size(float64(s.GetToolBytes()))+" for "+count(words, s.GetTools(), "tool", "tools")+", for "+cmp.Or(s.GetModel(), "a model still to be chosen")+".", ui.Prose)),
			group("Instructions", sections...), group("Tools", tools...), contextFiles(words, files), group("By how long the provider can cache it", tiers...))
	})
})

// sizeLine is a line of the prompt's size in bytes.
func sizeLine(words *lang.Language, label string, bytes, most, whole int64) element.Node {
	bar := element.Node(component.Box(component.Props{Style: ui.Fill}))
	if most > 0 {
		bar = component.Progress(component.ProgressProps{Value: float64(bytes), Max: float64(most), Props: component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}})
	}
	return component.Row(component.Props{Key: label, Gap: 1, FlexShrink: style.Off}, component.Text(label, ui.Line, style.Style{Width: 23, FlexShrink: style.Off}), bar,
		number(words.Size(float64(bytes)), 9), number(shareOf(words, bytes, max(whole, 1)), 5))
}

// plainName turns an ID of the server into words.
func plainName(id string) string {
	id = strings.ReplaceAll(strings.ReplaceAll(id, "_", " "), "-", " ")
	if id == "" {
		return id
	}
	return capital(id)
}

// capital begins a phrase with a capital letter.
func capital(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

// count writes a number with what it counts.
func count(words *lang.Language, n int64, one, many string) string {
	if n == 1 {
		return words.Number(n) + " " + one
	}
	return words.Number(n) + " " + many
}
