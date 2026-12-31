package web

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
)

// survey goes over every setting a person sees. For each it has not met yet it takes the link the client gives, waits until the page the link
// leads to shows it with its editor open, and notes every setting that page shows then. At the end it opens every page once more without a
// link. It knows no page by name: the pages are those the places registered.
const survey = `(async () => {
  const [{ schema }, { settingLink }, registry, router] = await Promise.all(['settingsform/schema', 'shell/nav', 'shell/registry', 'core/router'].map(m => import('/webapp/js/' + m + '.js')))
  const until = async (f, most = 20000) => { for (const end = performance.now() + most; performance.now() < end; await new Promise(r => setTimeout(r, 10))) { const v = f(); if (v) return v } return null }
  const settings = await until(() => schema().listed.value.length && schema().listed.value), listed = new Set(settings.map(s => s.key))
  const page = () => document.querySelector('.page:not([hidden])')
  const shown = {}, lost = [], links = {}
  // A long list grows as it is scrolled.
  const note = async () => {
    const p = page()
    await until(() => !p.querySelector('.skel'))
    for (let more; (more = [...p.querySelectorAll('.setlist .more')].find(m => !m.hidden && m.checkVisibility()));) { const n = p.querySelectorAll('.set').length; more.scrollIntoView(); if (!await until(() => more.hidden || p.querySelectorAll('.set').length > n, 5000)) break }
    for (const row of p.querySelectorAll('.set[data-key]')) if (listed.has(row.dataset.key) && row.checkVisibility()) (shown[row.dataset.key] ??= new Set()).add(p.dataset.page)
  }
  for (const s of settings) {
    const href = settingLink(s.key)
    links[s.key] = href ? router.parse(href).page : ''
    if (shown[s.key]) continue
    if (!href) { lost.push(s.key + ' has no link'); continue }
    router.go(href)
    const at = await until(() => { const row = page()?.querySelector('.set[data-key="' + CSS.escape(s.key) + '"]'); return row?.classList.contains('open') && row }, 8000)
    if (!at) { lost.push(s.key + ' does not open at ' + href + ', which shows the page ' + page()?.dataset.page + ' with ' + page()?.querySelectorAll('.set').length + ' settings: ' + page()?.innerText.replace(/\s+/g, ' ').slice(0, 200)); if (lost.length > 20) break }
    await note()
  }
  for (const { page: p } of registry.allPages()) { router.go(router.address(p.id)); await until(() => page()?.dataset.page === p.id); await note() }
  const { byKey, sections } = schema()
  const known = name => name === '*' || byKey.value.has(name) || sections.value.has(name) || settings.some(s => s.key.startsWith(name + '.'))
  return { Total: settings.length, Lost: lost, Links: links, Shown: Object.fromEntries(Object.entries(shown).map(([k, v]) => [k, [...v]])),
    Unknown: registry.allPages().flatMap(({ page: p }) => (p.areas ?? []).filter(a => !known(a)).map(a => p.id + ' claims ' + a)) }
})()`

// passing are the pages that take a person through settings where they stand and are the home of none.
var passing = []string{"setup"}

type surveyed struct {
	Total         int
	Lost, Unknown []string
	Links         map[string]string
	Shown         map[string][]string
}

// surveyHomes holds the places of a client to the rule: every setting of the server's schema is shown by exactly one page, and the link to it
// leads there.
func surveyHomes(t *testing.T, r *rig) surveyed {
	t.Helper()
	r.Until("the settings", `document.querySelector('.app')`)
	r.Press("Escape")
	r.Eval(survey+`.then(out => { window.surveyed = out }, e => { window.surveyed = { Lost: [String(e.stack ?? e)] } })`+`, 0`, nil)
	r.Within(8*time.Minute, "the end of the survey", "window.surveyed")
	var out surveyed
	r.Eval("window.surveyed", &out)
	if out.Total < 3000 && len(out.Lost) == 0 {
		t.Fatalf("The schema has %d settings, so the survey did not see it whole.", out.Total)
	}
	for _, line := range append(out.Lost, out.Unknown...) {
		t.Error(line)
	}
	for _, key := range slices.Sorted(maps.Keys(out.Links)) {
		on := slices.DeleteFunc(slices.Clone(out.Shown[key]), func(page string) bool { return slices.Contains(passing, page) })
		switch {
		case len(on) == 0:
			t.Errorf("%s is shown by no page.", key)
		case len(on) > 1:
			t.Errorf("%s is shown by several pages: %s.", key, strings.Join(on, ", "))
		case on[0] != out.Links[key]:
			t.Errorf("%s is shown by %s, and its link leads to %s.", key, on[0], out.Links[key])
		}
	}
	return out
}

// TestEverySettingHasOneHome goes over the whole schema with the places as they are registered.
func TestEverySettingHasOneHome(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Allow("404")
	surveyHomes(t, r)
}

// TestTheNearestClaimIsTheHome does the same with pages that claim settings in every way there is, and checks where some of them ended.
func TestTheNearestClaimIsTheHome(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	r.Allow("404")
	out := surveyHomes(t, r)
	for _, by := range []struct{ start, page, why string }{
		{"llamacpp.", "local-models", "it joins providers, and a page claims it by its name"},
		{"codex_app.", "providers", "the page of the providers claims it"},
		{"agent.model", "providers", "a page claims this one setting of the agent"},
		{"agent.goals.", "general", "nothing claims it"},
		{"signin_proxy.", "relay", "a page claims it"},
		{"curator.", "skills", "it sits under skills, though its key does not say so"},
		{"meet.", "meetings", "it sits under tools, and a page claims it by its name"},
		{"nemo_relay.", "hooks", "it sits under hooks, and is claimed by its own name"},
		{"tools.web.", "web", "it is claimed nearer than tools"},
		{"tools.mcp.", "mcp", "it is claimed nearer than tools"},
		{"tools.lsp.", "lsp", "it is claimed nearer than tools"},
		{"tools.checkpoints.", "steering", "it is claimed nearer than tools"},
		{"tools.verify.", "checks", "it is claimed nearer than tools"},
		{"tools.terminal.line_shell", "steering", "a page claims this one setting"},
		{"tools.terminal.", "sandbox", "it is claimed nearer than tools"},
		{"agent.busy_input_mode", "steering", "a page claims this one setting"},
		{"auxiliary.mcp.", "mcp", "it is claimed nearer than auxiliary"},
		{"gateway.access.", "access", "it joins gateway, and a page claims it by its name"},
		{"gateway.slack.", "general", "nothing claims it, though a page claims a section that joins the same one"},
		{"language.", "language", "it joins general, and a page claims it by its name"},
		{"wake_word.", "voice", "a page claims it"},
	} {
		found := 0
		for key, on := range out.Shown {
			if !strings.HasPrefix(key, by.start) || (by.start == "tools.terminal." && key == "tools.terminal.line_shell") {
				continue
			}
			found++
			if on = slices.DeleteFunc(slices.Clone(on), func(page string) bool { return slices.Contains(passing, page) }); !slices.Equal(on, []string{by.page}) {
				t.Errorf("%s is shown by %v and not by %s: %s.", key, on, by.page, by.why)
			}
		}
		if found == 0 {
			t.Errorf("The schema has no setting %s any more, so this shows nothing.", by.start)
		}
	}

	// The search over every setting shows one of another page as a link to it, and an old address goes on to it.
	r.Visit("general")
	r.Until("the settings", `document.querySelector('.page:not([hidden]) .set')`)
	r.Press("/")
	r.Type("messages while busy")
	const away = `document.querySelector('.page:not([hidden]) .set[data-away="agent.busy_input_mode"] .l')`
	r.Until("the setting as a link", away+`?.innerText.includes('Steering') && !`+row("agent.busy_input_mode"))
	r.Shot("settings-away")
	r.Press("ArrowDown")
	r.Until("the row of the link", `document.activeElement === `+away)
	r.Press("Enter")
	r.Until("the setting at home", `location.pathname === '/webapp/steering' && `+row("agent.busy_input_mode")+`?.classList.contains('open')`)
	r.Visit("general?setting=llamacpp")
	r.Until("the page of the section", `location.pathname === '/webapp/local-models' && document.querySelector('.page:not([hidden]) .set.open')`)
	r.Visit("providers?setting=curator.enabled")
	r.Until("the page of the setting", `location.pathname === '/webapp/skills' && document.querySelector('.page:not([hidden]) .set.open')`)
}

// TestTabsOnAPhone moves over more tabs than the window is wide. The words stay on one line, and the tab in use is in sight.
func TestTabsOnAPhone(t *testing.T) {
	r := open(t, options{Fixtures: true, Phone: true, Path: "parts"})
	r.See("This is part 1.")
	r.Press("Escape")
	const strip = `document.querySelector('.page:not([hidden]) .tabs')`
	inSight := func(name string) {
		t.Helper()
		r.Until(name+" in sight", `(() => { const s = `+strip+`.getBoundingClientRect(), b = [...`+strip+`.children].find(b => b.innerText === '`+name+`').getBoundingClientRect(); return b.left >= s.left - 1 && b.right <= s.right + 1 })()`)
	}
	r.Until("one line of words", `[...`+strip+`.children].every(b => { const r = document.createRange(); r.selectNodeContents(b.firstChild.nextSibling ?? b); return b.scrollHeight <= b.clientHeight + 1 && new Set([...r.getClientRects()].map(c => Math.round(c.top))).size <= 1 })`)
	r.Reach("Part number 1")
	r.Press("End")
	r.Until("the focus on the last tab", `document.activeElement.innerText === 'Part number 9'`)
	inSight("Part number 9")
	r.Press("Enter")
	r.See("This is part 9.")
	r.Shot("tabs-phone")
	// A link to a tab brings it into sight without the focus being on it.
	r.Visit("parts")
	r.See("This is part 1.")
	inSight("Part number 1")
	r.Visit("parts?tab=part-7")
	r.See("This is part 7.")
	inSight("Part number 7")
	r.Until("a page that did not move sideways", `document.documentElement.scrollWidth <= innerWidth`)
}

// TestSetupUsesTheEditorOfAPlace chooses the model in first-run setup. The place of the models brings an editor for it, so it works right there.
// Without that editor the step leads to the page that has it.
func TestSetupUsesTheEditorOfAPlace(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Fixtures: true, Path: "setup", Prepare: func(r *rig) {
		m.Offer(t, r.Conn)
		// With one provider the server takes that one's own model. The settings name another that nobody signed in to, so the choice is the person's.
		files := configv1connect.NewConfigServiceClient(r.Conn)
		own := ask(r, files.Files, &configv1.FilesRequest{}).GetOwn()
		text, err := os.ReadFile(own)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "\nagent:") || strings.HasPrefix(string(text), "agent:") {
			t.Fatal("The settings file names the agent's model already.")
		}
		ask(r, files.Write, &configv1.WriteRequest{Path: own, Text: string(text) + "\nagent:\n  provider: anthropic\n"})
	}})
	state := func() setupv1.StepState {
		for _, s := range ask(r, setupv1connect.NewSetupServiceClient(r.Conn).Plan, &setupv1.PlanRequest{}).GetSteps() {
			if s.GetId() == "model" {
				return s.GetState()
			}
		}
		t.Fatal("Setup has no step for the model any more.")
		return 0
	}
	if state() == setupv1.StepState_STEP_STATE_DONE {
		t.Fatal("The step is done before anybody took it: " + value(r, "agent.model"))
	}
	r.Press("Escape")
	const step = `shown('.setupstep.open')`
	r.Until("the steps", `shownAll(".steprow").some(e => e.innerText.startsWith('Model'))`)
	r.Eval(`shownAll(".steprow").find(e => e.innerText.startsWith('Model')).focus()`, nil)
	r.Press("Enter")
	r.Until("the editor in the step", step+`?.querySelector('.set[data-key="agent.model"].open .ed input')`)
	if r.Has(`.setupstep.open a.btn[href*="/providers"]`) {
		t.Error("The step sends the person away, though the editor is right there.")
	}
	r.Press("Tab", "Tab")
	r.Until("the field", `document.activeElement === `+step+`.querySelector('.ed input')`)
	r.Type("model-b")
	r.Until("the choice", step+`.querySelector('.models .m')?.innerText.includes('model-b')`)
	r.Press("Enter")
	r.Eventually("the model", func() bool { return strings.Contains(value(r, "agent.model"), "model-b") })
	r.Eventually("the step as done", func() bool { return state() == setupv1.StepState_STEP_STATE_DONE })
	r.Shot("setup-model")
}
