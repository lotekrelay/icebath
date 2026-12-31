package knobs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// knob names something that holds for a conversation.
type knob string

const (
	model       knob = "model"
	effort      knob = "effort"
	speed       knob = "speed"
	account     knob = "account"
	limit       knob = "limit" // What happens when the account runs out.
	mixture     knob = "mixture"
	personality knob = "personality"
	approvals   knob = "approvals"
	edits       knob = "edits"
	busy        knob = "busy"

	// The tables of the profile whose entries a conversation uses.
	shortcuts     knob = "shortcuts"
	quick         knob = "quick"
	personalities knob = "personalities"
)

// keys are the settings of the profile that the knobs of a conversation stand on. The server names each, describes it and lists its
// choices.
var keys = map[knob]string{effort: "agent.reasoning_effort", speed: "agent.service_tier", mixture: "agent.moa.active_preset",
	shortcuts: "agent.aliases", quick: "agent.quick_commands", personalities: "agent.prompt.personalities",
	personality: "agent.prompt.personality", approvals: "approvals.mode", edits: "tools.edit_approval", busy: "agent.busy_input_mode"}

// followed are the keys of keys and the presets the choice of a mixture is made of, in order.
var followed = func() []string {
	all := []string{"agent.moa.presets"}
	for _, key := range keys {
		all = append(all, key)
	}
	slices.Sort(all)
	return all
}()

// facts is what the server says about the conversation beside thread.Chat.
type facts struct {
	chat    thread.Chat
	profile string                // The profile of the conversation by its name, which stays the same as a new conversation starts.
	knobs   *agentv1.ChatResponse // The newest answer for this conversation, nil until one arrived.

	settings link.Data[map[string]*configv1.Setting]
	rules    link.Data[*approvalsv1.ListResponse]
	record   link.Data[record]
	limits   link.Data[*configv1.Setting] // What can happen when an account of the provider runs out.
	rule     *approvalsv1.ListResponse    // The newest answer of rules, which stays while the next is on its way.
	changes  int                          // Counts the changes to the settings of the profile.
	refresh  func()                       // Reads everything again.
	clock    func(time.Time) string       // Writes a time of day.
}

// record is the stored session, with the values it keeps for itself.
type record struct {
	session *sessionsv1.Session
	own     map[string]any // The choices made for this conversation.
	base    map[string]any // The profile's values the conversation started with.
}

// useFacts is a hook that reads what holds for the conversation, and reads it again when the settings, the session or the approval mode
// change, whoever changed them.
func useFacts(c *state.Ctx) facts {
	chat := state.Use(c, thread.Current)
	was, window := chat.State(), state.Use(c, state.Use(c, link.Current).Server())
	profile := cmp.Or(chat.Profile, window.Profile)
	f := facts{chat: chat, profile: profile, clock: link.Words(c).Clock}

	changes := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		count := 0
		return w.FollowSettings(ctx, profile, followed, func([]icebath.Change) { count++; emit(count) }, opts)
	}, profile)
	f.settings = link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]*configv1.Setting, error) {
		all := map[string]*configv1.Setting{}
		for _, key := range keys {
			got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: key, Profile: profile})
			if err != nil {
				return nil, err
			}
			all[key] = got.GetSetting()
		}
		return all, nil
	}, profile)
	f.rules = link.Load(c, func(ctx context.Context, conn link.Conn) (*approvalsv1.ListResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).List(ctx, &approvalsv1.ListRequest{Profile: profile, Session: chat.ID})
	}, profile, chat.ID)
	f.record = link.Load(c, func(ctx context.Context, conn link.Conn) (record, error) {
		if chat.ID == "" {
			return record{}, nil
		}
		return read(ctx, conn, profile, chat.ID)
	}, profile, chat.ID).On(c, link.TopicSessions)

	// The answer for a conversation that just started is on its way, and what held before it still does. That of another one says nothing here.
	ruled := state.UseRef(c, ruling{})
	if now, has := f.rules.Value(); has {
		ruled.Current = ruling{chat.ID, now}
	}
	if ruled.Current.id == chat.ID || ruled.Current.id == "" {
		f.rule = ruled.Current.rule
	}
	last := state.UseRef(c, latest{})
	if now, has := chat.Knobs.Value(); has {
		last.Current = latest{chat.ID, now}
	}
	if last.Current.id == chat.ID || last.Current.id == "" {
		f.knobs = last.Current.knobs // The answer for a conversation that just started is on its way, and what held before it still does.
	}

	atLimit := ""
	if f.knobs.GetAccounts() > 1 {
		atLimit = f.exhausted()
	}
	f.limits = link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.Setting, error) {
		if atLimit == "" {
			return nil, nil
		}
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: atLimit, Profile: profile})
		return got.GetSetting(), err
	}, profile, atLimit)

	asked, again := state.UseReducer(c, func(n, by int) int { return n + by }, 0)
	reload := state.UseEffectEvent(c, func(all bool) {
		f.settings.Reload()
		f.rules.Reload()
		if all {
			f.limits.Reload()
			f.record.Reload()
			chat.Knobs.Reload()
		}
	})
	seen, _ := changes.Value()
	state.UseEffect(c, func() state.Cleanup {
		if seen > 0 || asked > 0 || was.GetApprovalMode() != "" || was.GetYolo() {
			reload(asked > 0)
		}
		return nil
	}, state.On(seen, asked, was.GetApprovalMode(), was.GetYolo()))
	f.changes = seen
	f.refresh = func() { again(1) }
	return f
}

// ruling is an answer of ApprovalsService.List with the session it is about.
type ruling struct {
	id   string
	rule *approvalsv1.ListResponse
}

// latest is an answer of AgentService.Chat with the session it is about.
type latest struct {
	id    string
	knobs *agentv1.ChatResponse
}

// read returns the stored session with the values it keeps for itself, which the server hands over as JSON.
func read(ctx context.Context, conn link.Conn, profile, id string) (record, error) {
	got, err := sessionsv1connect.NewSessionServiceClient(conn).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: id, Profile: profile})
	if err != nil {
		return record{}, err
	}
	var kept struct {
		Settings struct {
			Values map[string]any `json:"values"`
			Base   map[string]any `json:"base"`
		} `json:"_settings"`
	}
	if raw := got.GetSession().GetModelConfig(); raw != "" {
		if err := json.Unmarshal([]byte(raw), &kept); err != nil {
			return record{}, fmt.Errorf("The server sent this conversation's settings in a form the client cannot read: %w", err)
		}
	}
	return record{got.GetSession(), kept.Settings.Values, kept.Settings.Base}, nil
}

// setting returns the profile's setting a knob stands on.
func (f facts) setting(k knob) *configv1.Setting {
	if k == limit {
		at, _ := f.limits.Value()
		return at
	}
	all, _ := f.settings.Value()
	return all[keys[k]]
}

// kept returns the value the conversation keeps for a setting, whether it was chosen for this conversation, and false when it keeps none.
func (f facts) kept(key string) (value string, own, has bool) {
	r, _ := f.record.Value()
	if v, found := r.own[key]; found && v != nil {
		return fmt.Sprint(v), true, true
	}
	if v, found := r.base[key]; found && v != nil {
		return fmt.Sprint(v), false, true
	}
	return "", false, false
}

// provider returns the provider of the conversation's model.
func (f facts) provider() string { return f.knobs.GetProvider() }

// exhausted is the setting that says what happens when an account of the conversation's provider runs out.
func (f facts) exhausted() string { return "providers." + f.provider() + ".on_exhausted" }

// profiled returns the value of the profile's setting of a knob. The server sends it as a line of YAML.
func profiled(s *configv1.Setting) string {
	return strings.Trim(cmp.Or(s.GetValue(), s.GetDefaultValue()), `'"`)
}

// now returns the value in force for a knob.
func (f facts) now(k knob) string {
	switch k {
	case model:
		return f.knobs.GetModel()
	case effort:
		return f.knobs.GetEffort()
	case speed:
		return f.knobs.GetSpeed()
	case account:
		return f.knobs.GetAccount()
	case mixture:
		return f.knobs.GetMixture()
	case busy:
		return f.knobs.GetBusy()
	case approvals:
		return f.rule.GetSessionMode()
	case limit:
		value, _, _ := f.kept(f.exhausted())
		return value
	}
	if value, _, has := f.kept(keys[k]); has {
		return value
	}
	return profiled(f.setting(k))
}

// own reports whether the value in force was chosen for this conversation.
func (f facts) own(k knob) bool {
	switch k {
	case model:
		return f.knobs.GetOwnModel()
	case effort:
		return f.knobs.GetOwnEffort()
	case speed:
		return f.knobs.GetOwnSpeed()
	case mixture:
		return f.knobs.GetOwnMixture()
	case busy:
		return f.knobs.GetOwnBusy()
	case approvals:
		return f.now(approvals) != ""
	case account:
		return f.knobs.GetAccount() != ""
	case limit:
		_, own, _ := f.kept(f.exhausted())
		return own
	}
	_, own, _ := f.kept(keys[k])
	return own
}

// source says where the value in force comes from, for the end of a sentence.
func (f facts) source(k knob) string {
	from := ""
	switch k {
	case effort:
		from = f.knobs.GetEffortFrom()
	case speed:
		from = f.knobs.GetSpeedFrom()
	}
	switch {
	case from == "subagent":
		return "set for this subagent"
	case from == "run":
		return "set for this run"
	case from == "model":
		return "kept for " + f.knobs.GetModel()
	case f.own(k):
		return "chosen for this conversation"
	case k == effort && from == "":
		return "the model's own default"
	case k == account:
		return "chosen by " + f.knobs.GetProviderTitle()
	}
	return "from the profile"
}

// tag is source in a word or two, for a narrow column.
func (f facts) tag(k knob) string {
	switch source := f.source(k); {
	case strings.HasPrefix(source, "chosen for"), strings.HasPrefix(source, "set for"):
		return "chosen here"
	case strings.HasPrefix(source, "kept for"):
		return "this model"
	case source == "from the profile":
		return "profile"
	}
	return "default"
}

// words returns what a person calls the value of a knob, in the server's words.
func (f facts) words(k knob, value string) string {
	switch k {
	case model:
		if value == "" {
			return "No model"
		}
		return value
	case account:
		return cmp.Or(f.knobs.GetAccountTitle(), "The provider chooses")
	case approvals:
		return titled(f.setting(k), f.rule.GetEffectiveMode())
	}
	if value == "" {
		switch k {
		case effort:
			return "Default"
		case limit:
			return "As the provider says"
		}
		return "None"
	}
	return titled(f.setting(k), value)
}

// titled returns the server's title for a value of a setting, and the value itself when it has none.
func titled(s *configv1.Setting, value string) string {
	for _, o := range s.GetOptions() {
		if o.GetValue() == value && o.GetTitle() != "" {
			return o.GetTitle()
		}
	}
	return capital(value)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// unasked reports whether the agent runs risky commands without asking in this conversation.
func (f facts) unasked() bool {
	return f.chat.State().GetYolo() || f.rule.GetSkipped() || f.rule.GetLaunched() || f.rule.GetEffectiveMode() == "off"
}

// tokens writes a count of tokens as 850, 200k or 1.5M.
func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1_000_000), ".0") + "M"
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprint(n)
}
