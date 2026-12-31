package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// knobsHold reads what holds for a conversation from the server.
func knobsHold(r *rig, id string) *agentv1.ChatResponse {
	return ask(r, r.agent().Chat, &agentv1.ChatRequest{SessionId: id})
}

func knobsKept(r *rig, id string) string {
	return ask(r, r.sessions().Resolve, &sessionsv1.ResolveRequest{Ref: id}).GetSession().GetModelConfig()
}

func knobsSetting(r *rig, key string) string {
	return ask(r, configv1connect.NewConfigServiceClient(r.Conn).Get, &configv1.GetRequest{Key: key}).GetSetting().GetValue()
}

// knobsPicker waits for the picker, filters it and takes the first choice.
func knobsPicker(r *rig, words string) {
	r.t.Helper()
	r.Until("the picker", `document.activeElement.getAttribute('role') === 'combobox'`)
	r.Type(words)
	r.Press("Enter")
}

// knobsReach moves how far the next choice goes by steps, and comes back to the filter.
func knobsReach(r *rig, steps int) {
	r.t.Helper()
	r.Until("the picker", `document.activeElement.getAttribute('role') === 'combobox' && document.querySelector('.reach')`)
	r.Press("Tab")
	r.Until("the reach", `document.activeElement.closest('.reach')`)
	for range steps {
		r.Press("ArrowRight")
	}
	r.Press("Space", "Shift+Tab")
}

func knobsShut(r *rig) {
	r.t.Helper()
	r.Until("no picker", `!document.querySelector('.picker')`)
	asksFocused(r)
}

// knobsPalette opens a control by its name.
func knobsPalette(r *rig, name string) {
	r.t.Helper()
	r.Until("nothing over the page", `!document.querySelector('.scrim, .popbox')`)
	r.Press("Ctrl+K")
	r.Until("the palette", `document.querySelector('.pal input') === document.activeElement`)
	r.Type(name)
	r.Until("the command", `document.querySelector('.pal [aria-selected=true]')?.innerText.includes(`+quoted(name)+`)`)
	r.Press("Enter")
}

// TestChatAsksKnobsModel picks a model before the first message, for the next reply alone and for new conversations, and takes it back.
func TestChatAsksKnobsModel(t *testing.T) {
	m := newModel(t)
	knobsPriced(t, m)
	r := talk(t, m, options{})
	r.See("from the profile")
	r.Press("Alt+M")
	r.See("model-old")
	r.Shot("knobs-model")
	r.Type("old model")
	r.Press("Enter")
	r.See("Use it and stop asking")
	r.Until("the safe answer with the focus", `document.activeElement.innerText === 'Pick another model'`)
	r.Shot("knobs-model-warning")
	r.Press("Enter")
	r.Until("the filter", `document.activeElement.getAttribute('role') === 'combobox'`)
	r.Type("old model")
	r.Press("Enter")
	r.See("Use it and stop asking")
	r.ReachBack("Use it")
	r.Press("Enter")
	knobsShut(r)
	id := r.Session()
	r.Eventually("the model", func() bool { k := knobsHold(r, id); return k.GetModel() == "maker/model-old" && k.GetOwnModel() })
	r.See("chosen for this conversation")
	r.Press("Alt+M")
	knobsPicker(r, "default")
	knobsShut(r)
	r.Eventually("the default", func() bool { k := knobsHold(r, id); return k.GetModel() == "model-a" && !k.GetOwnModel() })

	r.Press("Alt+M")
	knobsReach(r, 1)
	r.Type("cheap")
	r.Press("Enter")
	knobsShut(r)
	r.Eventually("a model for one reply", func() bool { return knobsHold(r, id).GetModelOnce() == "maker/model-cheap" })
	r.See("For the next reply only")
	r.Shot("knobs-once")
	r.Press("Alt+M")
	knobsReach(r, 2)
	r.Type("cheap")
	r.Press("Enter")
	knobsShut(r)
	r.Eventually("the profile's model", func() bool {
		return ask(r, r.providers().List, &providerv1.ListRequest{}).GetPrimaryModel() == "maker/model-cheap"
	})
}

// knobsPriced has the scripted model list its models with prices, one of them on its way out, which the server warns about.
func knobsPriced(t *testing.T, m *model) {
	at, err := url.Parse(strings.TrimSuffix(m.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(at)
	proxy.FlushInterval = -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			proxy.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"model-a","object":"model","context_length":200000,"pricing":{"prompt":"0.000003","completion":"0.000015"}},
			{"id":"maker/model-old","name":"Old Model","object":"model","status":"deprecated","context_length":1000000,"pricing":{"prompt":"0.00001","completion":"0.00004"}},
			{"id":"maker/model-cheap","name":"Cheap Model","object":"model","context_length":32000,"pricing":{"prompt":"0.0000001","completion":"0.0000002"}}]}`)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	m.URL = server.URL + "/v1"
}

// TestChatAsksKnobsEffortSpeedBusy sets each by keyboard and takes it back, and reads what the server says.
func TestChatAsksKnobsEffortSpeedBusy(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Until("the steps", `document.querySelector('.steps button')`)
	r.Press("Alt+N")
	r.Until("a step with the focus", `document.activeElement.closest('.steps')`)
	r.Press("ArrowRight", "ArrowRight", "ArrowRight")
	var want string
	r.Eval(`document.activeElement.getAttribute('aria-label').toLowerCase()`, &want)
	id := r.Session()
	r.Eventually("the effort "+want, func() bool { k := knobsHold(r, id); return k.GetEffort() == want && k.GetOwnEffort() })
	r.Until("the effort on the page", `!document.querySelector('.steps.aims') && document.querySelector('.effort').innerText.toLowerCase().includes(`+quoted(want)+`)`)
	r.Shot("knobs-effort")
	r.Reach("Use the default for")
	r.Press("Enter")
	r.Eventually("the default effort", func() bool { return !knobsHold(r, id).GetOwnEffort() })

	r.ReachBack("Effort")
	r.Press("Enter")
	knobsReach(r, 1)
	r.Type("low")
	r.Press("Enter")
	r.Eventually("the effort of the model", func() bool { k := knobsHold(r, id); return k.GetModelEffort() == "low" && k.GetEffort() == "low" })
	r.See("Kept for model-a")

	r.Press("Alt+S")
	r.See("Applies to")
	r.Shot("knobs-speed")
	knobsPicker(r, "ultra")
	r.Eventually("the speed", func() bool { k := knobsHold(r, id); return k.GetSpeed() == "ultrafast" && k.GetOwnSpeed() })
	r.Until("no picker", `!document.querySelector('.picker')`)
	r.Press("Alt+S")
	knobsPicker(r, "default")
	r.Eventually("the speed again", func() bool { return !knobsHold(r, id).GetOwnSpeed() })

	knobsPalette(r, "Messages while a reply runs")
	knobsPicker(r, "queue")
	r.Eventually("the busy handling", func() bool { k := knobsHold(r, id); return k.GetBusy() == "queue" && k.GetOwnBusy() })
	knobsPalette(r, "Messages while a reply runs")
	knobsPicker(r, "default")
	r.Eventually("the busy handling again", func() bool { return !knobsHold(r, id).GetOwnBusy() })
}

// TestChatAsksKnobsApprovals turns the requests off for the conversation, which asks first in the server's words, and on again.
func TestChatAsksKnobsApprovals(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.See("Ask before commands: always")
	r.Say("hello")
	id := r.Session()
	r.See("Understood.")
	mode := func() *approvalsv1.ListResponse {
		return ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).List, &approvalsv1.ListRequest{Session: id})
	}
	r.Reach("Ask before commands")
	r.Press("Enter")
	r.Until("the picker", `document.querySelectorAll('.pick').length > 2`)
	r.Shot("knobs-approvals")
	knobsPicker(r, "never")
	r.See("Let the agent do more without asking?")
	r.Shot("knobs-approvals-ask")
	r.Press("Escape")
	r.Gone("Let the agent do more")
	if mode().GetSkipped() {
		t.Fatal("The approvals went off without the person's word.")
	}
	r.Press("Enter")
	r.See("Let the agent do more without asking?")
	r.Reach("Allow it")
	r.Press("Enter")
	r.Eventually("the approvals off", func() bool { return mode().GetSkipped() && mode().GetSessionMode() == "off" })
	r.See("Approvals are off")
	r.Until("the warning color", `[...document.querySelectorAll('.btn.warned')].some(b => b.innerText === 'Approvals are off')`)
	r.Shot("knobs-off")
	knobsPalette(r, "Ask before commands")
	knobsPicker(r, "same as")
	r.Eventually("the profile's mode again", func() bool { return !mode().GetSkipped() && mode().GetSessionMode() == "" })
	r.See("Ask before commands: always")

	knobsPalette(r, "Ask before edits")
	knobsPicker(r, "always")
	r.Eventually("the policy for edits", func() bool { return strings.Contains(knobsKept(r, id), `"tools.edit_approval":"ask"`) })
	r.See("Ask before edits: always")
	knobsPalette(r, "Ask before edits")
	knobsPicker(r, "protected")
	r.See("Let the agent do more without asking?")
	r.Reach("Allow it")
	r.Press("Enter")
	r.Eventually("the wider policy", func() bool { return strings.Contains(knobsKept(r, id), `"tools.edit_approval":"session"`) })
}

// TestChatAsksKnobsPanel goes over the panel with everything: the mixture, the personality, the project, the accounts, and all of it back to the
// defaults, which the server confirms with a request of its own.
func TestChatAsksKnobsPanel(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		asksTwoAccounts(r)
		using := knobsHold(r, "").GetProvider()
		asksSet("agent.moa.presets", "{council: {provider: "+using+", model: model-a, reference_models: ['"+using+":model-b'], enabled: true}}")(r)
		ask(r, projectsv1connect.NewProjectServiceClient(r.Conn).Create, &projectsv1.CreateRequest{Name: "Glacier", Folders: []string{scratch(t)}})
	}})
	r.Say("hello")
	id := r.Session()
	r.See("Understood.")
	r.Press("Alt+O")
	r.Until("the panel with the focus in it", `document.activeElement.closest('.hold')`)
	r.Shot("knobs-panel")
	for _, one := range []struct {
		name, words string
		holds       func() bool
	}{
		{"Account", "work", func() bool { return knobsHold(r, id).GetAccountTitle() == "Work" }},
		{"Account limit", "switch", func() bool { return strings.Contains(knobsKept(r, id), `on_exhausted":"rotate"`) }},
		{"Mixture", "council", func() bool { return knobsHold(r, id).GetMixture() == "council" }},
		{"Personality", "pirate", func() bool { return strings.Contains(knobsKept(r, id), `"agent.prompt.personality":"pirate"`) }},
		{"Project", "glacier", func() bool {
			return ask(r, projectsv1connect.NewProjectServiceClient(r.Conn).List, &projectsv1.ListRequest{Session: id}).GetHere() != ""
		}},
	} {
		r.Until("the control "+one.name, `(() => { const b = [...document.querySelectorAll('.hold .knob')].find(b => b.children[0].innerText.toLowerCase().startsWith(`+quoted(strings.ToLower(one.name))+`) && (`+quoted(one.name)+` !== 'Account' || b.children[0].innerText === 'Account')); b?.focus(); return b && document.activeElement === b })()`)
		r.Press("Enter")
		knobsPicker(r, one.words)
		r.Eventually(one.name+" to hold", one.holds)
		r.Until("no picker", `!document.querySelector('.picker')`)
		r.Until("the focus on the control again", `document.activeElement.closest('.hold')`)
	}
	r.Shot("knobs-panel-chosen")
	r.Reach("Use the defaults for all of it")
	r.Press("Enter")
	r.See("It takes back what was chosen for this conversation")
	r.Until("a settled request", `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`)
	r.Shot("knobs-reset")
	r.Press("Ctrl+Alt+1")
	r.Eventually("everything back", func() bool {
		k := knobsHold(r, id)
		return k.GetMixture() == "" && k.GetAccount() == "" && !strings.Contains(knobsKept(r, id), `on_exhausted":"rotate"`)
	})
}

// TestChatAsksKnobsCommands types the commands the server answers with a control.
func TestChatAsksKnobsCommands(t *testing.T) {
	r := talk(t, newModel(t), options{})
	for range 2 {
		for _, one := range []struct{ line, title string }{{"/model", "Model"}, {"/reasoning", "Reasoning effort"}, {"/personality", "Personality"}} {
			r.Type(one.line + " ")
			r.Press("Enter")
			r.Until("the control of "+one.line, `document.querySelector('[role=dialog]')?.innerText.startsWith(`+quoted(one.title)+`) && document.activeElement.getAttribute('role') === 'combobox'`)
			r.Press("Escape")
			knobsShut(r)
		}
	}
}

// TestChatAsksKnobsShortcuts adds and removes a shortcut, a quick command and a personality of the profile in the panel.
func TestChatAsksKnobsShortcuts(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Until("the page", `document.querySelector('.steps')`)
	r.Visit("chat?panel=settings&about=shortcuts")
	r.Until("the three tables", `document.querySelectorAll('.holds .set').length === 3`)
	r.Shot("knobs-shortcuts")
	names := func() (all []string) {
		for _, a := range ask(r, r.agent().Aliases, &agentv1.AliasesRequest{}).GetAliases() {
			all = append(all, "alias "+a.GetName()+" "+a.GetModel())
		}
		for _, q := range ask(r, r.agent().QuickCommands, &agentv1.QuickCommandsRequest{}).GetCommands() {
			all = append(all, "quick "+q.GetName()+" "+q.GetCommand())
		}
		for _, v := range ask(r, r.agent().Personalities, &agentv1.PersonalitiesRequest{}).GetPersonalities() {
			all = append(all, "voice "+v.GetName())
		}
		return all
	}
	add := func(table, name string, values ...string) {
		t.Helper()
		r.Until("the table "+table, `(() => { const l = document.querySelector('.holds .set[data-key="`+table+`"] > .l'); l?.focus(); return l && document.activeElement === l })()`)
		r.Press("Enter")
		var adds string
		r.Until("the way to add one", `document.querySelector('.holds .set[data-key="`+table+`"] .adder button')`)
		r.Eval(`document.querySelector('.holds .set[data-key="`+table+`"] .adder button').innerText`, &adds)
		r.Reach(adds)
		r.Press("Enter")
		r.Until("the form", `document.activeElement.matches('.newentry input')`)
		for i, value := range append([]string{name}, values...) {
			if i > 0 {
				r.Press("Tab")
				r.Until("the next field", `document.activeElement.matches('.newentry input') && document.activeElement.value === ''`)
			}
			r.Type(value)
			r.Until("the field with "+value, `document.activeElement.value === `+quoted(value))
		}
		r.Shot("knobs-add-" + strings.TrimPrefix(table, "agent."))
		r.Press("Enter")
	}
	landed := func() {
		r.Until("the focus in the new entry", `!document.querySelector('.newentry') && document.activeElement.closest('.entry')`)
	}
	add("agent.aliases", "quickie", "model-b")
	r.Eventually("the shortcut", func() bool { return slices.Contains(names(), "alias quickie model-b") })
	landed()
	add("agent.quick_commands", "where", "echo here")
	r.Eventually("the quick command", func() bool { return slices.Contains(names(), "quick where echo here") })
	landed()
	add("agent.prompt.personalities", "gruff", "Rough", "Answer like a sailor.")
	r.Eventually("the personality", func() bool { return slices.Contains(names(), "voice gruff") })
	r.Shot("knobs-shortcut-added")
	if r.Shows("is there already") {
		t.Error("The form says of its own entry that the name is taken.")
	}
	// The shortcut gets another model, and then another name with everything in it.
	r.Until("its entry", `(() => { const b = document.querySelector('.holds [aria-label="Edit quickie"]'); b?.focus(); return b && document.activeElement === b })()`)
	if r.Has(`.holds [aria-label="Edit quickie"][aria-expanded=false]`) {
		r.Press("Enter")
	}
	r.Until("the field of the model", `(() => { const l = document.querySelector('.holds .set[data-key="agent.aliases"] .entry .set > .l[aria-label^="Model"]'); l?.focus(); return l && document.activeElement === l })()`)
	r.Press("Enter")
	r.Until("the field", `document.activeElement.matches('.entry .set input')`)
	r.Clear()
	r.Type("model-a")
	r.Until("the model in the list", `[...document.querySelectorAll('.holds .entry [role=option], .holds .entry .m')].some(e => e.innerText.includes('model-a'))`)
	r.Press("Enter")
	r.Eventually("the other model", func() bool { return slices.Contains(names(), "alias quickie model-a") })
	r.ReachBack("Name")
	r.Clear()
	r.Type("speedy")
	r.Press("Enter")
	r.Eventually("the other name", func() bool {
		all := names()
		return slices.Contains(all, "alias speedy model-a") && !slices.Contains(all, "alias quickie model-a")
	})
	for _, name := range []string{"speedy", "where", "gruff"} {
		r.Until("the way to remove "+name, `(() => { const b = document.querySelector('.holds [aria-label="Remove `+name+`"]:not([disabled])'); b?.focus(); return b && document.activeElement === b })()`)
		r.Press("Enter")
		r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes(`+quoted("Remove "+name+"?")+`)`)
		r.Reach("Remove")
		r.Press("Enter")
		r.Eventually("no "+name, func() bool {
			return !slices.ContainsFunc(names(), func(s string) bool { return strings.Contains(s, " "+name) })
		})
	}
}

// TestChatAsksKnobsChecks checks the fallback models, reads the .env file again, and shows the battery only where the server has one.
func TestChatAsksKnobsChecks(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		asksSet("agent.fallback_providers", "['"+knobsHold(r, "").GetProvider()+":model-b']")(r)
	}})
	r.Until("the page", `document.querySelector('.steps')`)
	r.Visit("chat?panel=settings&about=checks")
	r.Reach("Check them")
	r.Press("Enter")
	r.Until("the verdict", `document.querySelector('.verdicts li')?.innerText.includes('Ready')`)
	r.Reach("Ask each for an answer")
	r.Press("Enter")
	r.See("Ask every fallback model for an answer?")
	r.Reach("Ask them")
	r.Press("Enter")
	r.Until("the answer", `document.querySelector('.verdicts li')?.innerText.includes('Answers')`)
	path := ask(r, r.agent().ReloadEnv, &agentv1.ReloadEnvRequest{}).GetPath()
	if err := os.WriteFile(filepath.Clean(path), []byte(asksRead(path)+"\nKNOBS_PROBE=one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Reach("Read it again")
	r.Press("Enter")
	r.See("KNOBS_PROBE")
	r.Shot("knobs-checks")
	if has := ask(r, r.agent().Battery, &agentv1.BatteryRequest{}).GetAvailable(); has {
		r.See("Battery of the server")
	} else if r.Shows("Battery of the server") {
		t.Error("The page shows a battery the server does not have.")
	}
}

// TestChatAsksKnobsDefaults opens the settings behind the conversations, single settings included, and saves one.
func TestChatAsksKnobsDefaults(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Until("the page", `document.querySelector('.steps')`)
	r.Visit("chat?panel=defaults&setting=agent.busy_input_mode")
	r.Until("the setting open", `document.querySelector('.set.open[data-key="agent.busy_input_mode"]')`)
	r.Shot("knobs-defaults")
	r.Until("a setting of a section", `document.querySelectorAll('.set').length > 5`)
	r.Until("the choice", `(() => { const o = [...document.querySelectorAll('.set.open .ed [role=radio], .set.open .ed button, .set.open .ed label')].find(o => o.innerText.startsWith('Queue')); o?.focus(); return o && document.activeElement === o })()`)
	r.Press("Space")
	r.Eventually("the saved default", func() bool { return strings.Contains(knobsSetting(r, "agent.busy_input_mode"), "queue") })
	r.Eventually("what a new conversation does", func() bool { k := knobsHold(r, ""); return k.GetBusy() == "queue" && !k.GetOwnBusy() })
}

// TestChatAsksKnobsHeld changes a conversation another window holds. The server's refusal stands in the picker, and nothing changes.
func TestChatAsksKnobsHeld(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Door: true, Path: "chat", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	id := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Title: "Their work", Directory: scratch(t)}).GetSession().GetId()
	ask(r, r.agent().Send, &agentv1.SendRequest{SessionId: id, Text: "mine", RequestId: "one"})
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.See("Their work")
	r.Visit("chat/" + id)
	r.Until("the model", `document.querySelector('.model-at')?.innerText.includes('model-a')`)
	r.Allow("failed_precondition", "412", "400")
	r.Press("Alt+S")
	knobsPicker(r, "ultra")
	r.Until("the refusal in the picker", `document.querySelector('.picker .outcome.bad')?.innerText.includes('another window')`)
	r.Shot("knobs-refused")
	if knobsHold(r, id).GetOwnSpeed() {
		t.Fatal("The window changed a conversation another one holds.")
	}
}

// TestChatAsksKnobsLook takes the pictures in the light and on a phone, where Alt+M and Alt+N open the picker and the head has the two facts.
func TestChatAsksKnobsLook(t *testing.T) {
	for name, o := range map[string]options{"light": {Light: true}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t)
			knobsPriced(t, m)
			r := talk(t, m, o)
			r.Say("hello")
			r.See("Understood.")
			if o.Phone {
				r.Until("the facts in the head", `/^Default, \d+%$/.test(document.querySelector('.ph .only-mid').innerText)`)
			}
			check := func(what string) {
				t.Helper()
				r.Shot("knobs-" + what + "-" + name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				far = slices.DeleteFunc(far, func(e string) bool { return strings.Contains(e, "What can be done with") }) // The list of conversations is another part's.
				if len(wrong)+len(far) > 0 {
					t.Errorf("%s:\n%s", what, strings.Join(append(wrong, far...), "\n"))
				}
			}
			r.Press("Alt+M")
			r.See("model-old")
			check("model")
			r.Press("Escape")
			knobsShut(r)
			r.Press("Alt+O")
			r.Until("the panel", `document.activeElement.closest('.hold')`)
			check("panel")
			for _, tab := range []struct{ name, ready string }{{"shortcuts", `document.querySelectorAll('.holds .set').length === 3`}, {"checks", `document.querySelector('.checks .btn')`}} {
				r.Visit("chat/" + r.Session() + "?panel=settings&about=" + tab.name)
				r.Until("the "+tab.name, tab.ready)
				check(tab.name)
			}
			r.Visit("chat/" + r.Session() + "?panel=defaults")
			r.Until("the defaults", `document.querySelectorAll('.setform .set').length > 5`)
			check("defaults")
			r.Visit("chat/" + r.Session())
			r.Until("no panel", `!document.querySelector('.with-panel')`)
			knobsPalette(r, "Ask before commands")
			r.Until("the picker", `document.querySelectorAll('.pick').length > 4`)
			check("approvals")
			knobsPicker(r, "never")
			r.See("Let the agent do more without asking?")
			check("approvals-ask")
			r.Reach("Allow it")
			r.Press("Enter")
			r.See("Approvals are off")
			r.Until("no picker", `!document.querySelector('.picker')`)
			check("off")
			for _, one := range []struct{ key, name string }{{"Alt+S", "speed"}, {"Alt+M", "warning"}} {
				r.Press(one.key)
				if one.name == "warning" {
					knobsPicker(r, "old model")
					r.See("Use it and stop asking")
				}
				r.Until("the choices", `document.querySelector('.pick, .guard .btn')`)
				check(one.name)
				r.Press("Escape")
				r.Until("no picker", `!document.querySelector('.picker')`)
			}
			knobsPalette(r, "Effort")
			if o.Phone {
				knobsPicker(r, "high")
				r.Until("no picker", `!document.querySelector('.picker')`)
			} else {
				r.Until("a step with the focus", `document.activeElement.closest('.steps')`)
				r.Press("ArrowRight", "ArrowRight", "ArrowRight", "ArrowRight")
			}
			r.Eventually("an effort", func() bool { return knobsHold(r, r.Session()).GetOwnEffort() })
			check("effort")
			r.Press("Alt+O")
			r.Until("the way back to the defaults", `document.querySelector('.reset .btn')?.scrollIntoView() || !!document.querySelector('.reset .btn')`)
			check("panel-chosen")
			r.Until("it with the focus", `(() => { const b = document.querySelector('.reset .btn'); b.focus(); return document.activeElement === b })()`)
			r.Press("Enter")
			r.See("It takes back what was chosen for this conversation")
			check("reset")
			r.Until("a settled request", asksStill)
			r.Press("Ctrl+Alt+0")
			r.Until("no request", `!document.querySelector('.asks > .ask')`)
			r.Visit("chat/" + r.Session() + "?panel=settings&about=shortcuts")
			r.Until("the table", `(() => { const l = document.querySelector('.holds .set > .l'); l?.focus(); return l && document.activeElement === l })()`)
			r.Press("Enter")
			r.Reach("Add a")
			r.Press("Enter")
			r.Until("the form", `document.activeElement.matches('.newentry input')`)
			r.Type("quickie")
			check("add")
		})
	}
}
