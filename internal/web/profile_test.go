package web

import (
	"fmt"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
)

const (
	turns  = "agent.goals.max_turns"
	ticker = "widgets.ticker.yahoo"
)

// twoProfiles opens a window in the profile default beside a second one, work, whose number of turns is 77.
func twoProfiles(t *testing.T) *rig {
	t.Helper()
	r := open(t, options{})
	r.Press("Escape")
	r.Eval(`Promise.all(['link/call', 'gen/profile'].map(m => import('/webapp/js/' + m + '.js'))).then(([{ send }, { ProfileService }]) => send(ProfileService.Create({ name: 'work' })))`, nil)
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: turns, Value: "77", Profile: "work"})
	r.watchCalls()
	return r
}

// watchCalls has the page write down its calls and hold back the answers a test names.
func (r *rig) watchCalls() {
	r.t.Helper()
	// Requests are written down with their profile, and those whose path holds the text in window.hold wait until let() is called.
	r.Eval(`(() => {
		const real = window.fetch
		window.sent = []; window.waits = []; window.hold = ''; window.lose = ''
		window.let = () => { window.hold = ''; for (const go of window.waits.splice(0)) go() }
		window.fetch = async (url, init) => {
			const path = String(url), profile = init?.headers?.['Icebath-Profile'] ?? ''
			window.sent.push(path.split('/').pop() + ' ' + profile)
			if (window.lose && path.includes(window.lose)) { window.lose = ''; throw new TypeError('The connection was lost.') }
			const answer = await real(url, init)
			if (window.hold && path.includes(window.hold)) await new Promise(go => window.waits.push(go))
			return answer
		}
	})()`, nil)
}

// in reads a setting of one profile back from the server.
func (r *rig) in(profile, key string) string {
	r.t.Helper()
	return ask(r, configv1connect.NewConfigServiceClient(r.Conn).Get, &configv1.GetRequest{Key: key, Profile: profile}).GetSetting().GetValue()
}

// holds waits until a setting has a value in a profile.
func (r *rig) holds(profile, key, want string) {
	r.t.Helper()
	r.Eventually(fmt.Sprintf("%s = %s in %s", key, want, profile), func() bool { return r.in(profile, key) == want })
}

// moves puts the window in another profile at once, as the server's word that a profile is gone does.
func (r *rig) moves(profile string) {
	r.t.Helper()
	r.Eval(`import('/webapp/js/link/server.js').then(m => m.moveTo('`+profile+`'))`, nil)
	r.Until("the window in "+profile, `document.querySelector('.top .chip').innerText.includes('@`+profile+`')`)
}

// TestNothingOfTheProfileBeforeShows holds back what the server answers for one profile until the window works in another one.
func TestNothingOfTheProfileBeforeShows(t *testing.T) {
	r := twoProfiles(t)
	shows := func(text string) string {
		return row(turns) + `?.querySelector('.va').innerText.startsWith('` + text + `')`
	}
	r.setting(turns)
	r.Until("the value of default", shows("20"))

	// The list of the new profile is on its way: the old values are gone at once.
	r.Eval(`window.hold = 'ConfigService/List'`, nil)
	r.moves("work")
	r.Until("the list on its way", `window.waits.length > 0`)
	r.still()
	r.Until("nothing of default", `!(`+shows("20")+`)`)
	r.Eval(`window.let()`, nil)
	r.Until("the value of work", shows("77"))
	r.moves("default")
	r.Until("the value of default again", shows("20"))

	// A save of default is answered once the window works in work.
	r.setting(turns)
	r.Press("Tab")
	r.Clear()
	r.Type("60")
	r.Eval(`window.hold = 'ConfigService/SetAll'`, nil)
	r.Press("Enter")
	r.Until("the save on its way", `window.waits.length > 0`)
	r.moves("work")
	r.Until("the value of work", shows("77"))
	r.Eval(`window.let()`, nil)
	r.See("Saved")
	r.still()
	r.Until("still the value of work", shows("77"))
	r.holds("default", turns, "60")
	r.holds("work", turns, "77")
}

// TestAPressStaysWithItsProfile sets something off in one profile and lets the window move before the request goes out.
func TestAPressStaysWithItsProfile(t *testing.T) {
	r := twoProfiles(t)
	r.Allow("400")
	save := func(text string) {
		r.setting(turns)
		r.Press("Tab")
		r.Clear()
		r.Type(text)
		r.Press("Enter")
	}

	// Undo takes back what the notice is about, where it was done.
	save("60")
	r.holds("default", turns, "60")
	r.See("Undo")
	r.moves("work")
	r.Press("Ctrl+Z")
	r.holds("default", turns, "20")
	r.holds("work", turns, "77")

	// A save that waits for the one before it is not made in the other profile, and says so.
	r.moves("default")
	r.setting(turns)
	r.Until("the value of default", row(turns)+`.querySelector('.va').innerText.startsWith('20')`)
	r.Eval(`window.hold = 'ConfigService/SetAll'`, nil)
	save("61")
	r.Until("the first save on its way", `window.waits.length === 1`)
	r.Clear()
	r.Type("62")
	r.Press("Enter")
	r.moves("work")
	r.Eval(`window.let()`, nil)
	r.See("was not saved. This window moved from the profile default to work first.")
	r.still()
	r.holds("default", turns, "61")
	r.holds("work", turns, "77")

	// What was typed and not saved stays behind as well, and says so.
	r.moves("default")
	r.setting(turns)
	r.Until("the value of default", row(turns)+`.querySelector('.va').innerText.startsWith('61')`)
	r.Press("Tab")
	r.Clear()
	r.Type("63")
	r.Eval(`document.querySelectorAll('.toast button[aria-label=Close]').forEach(b => b.click())`, nil)
	r.moves("work")
	r.See("was not saved. This window moved from the profile default to work first.")
	r.still()
	r.holds("default", turns, "61")
	r.holds("work", turns, "77")

	// A question is closed with the profile it was asked in, and nothing is done.
	r.moves("default")
	r.setting(ticker)
	r.Press("Space")
	r.Until("the question", inDialog)
	r.moves("work")
	r.Until("no question", `!`+inDialog)
	r.See("Nothing was done. This window moved from the profile default to work before you answered.")
	r.still()
	r.holds("default", ticker, "false")
	r.holds("work", ticker, "false")

	// A call that waits for a server that restarted goes to the profile it was made in.
	r.moves("default")
	r.Eval(`(async () => {
		const [{ act }, { did }, { SessionService }] = await Promise.all(['link/act', 'link/outcome', 'gen/sessions'].map(m => import('/webapp/js/' + m + '.js')))
		window.sent.length = 0
		window.lose = 'SessionService/Create'
		act('Start a conversation', () => SessionService.Create({}), () => did()).run()
	})()`, nil)
	r.Until("the lost call", `window.sent.filter(s => s.startsWith('Create ')).length === 1`)
	r.moves("work")
	r.Eval(`import('/webapp/js/link/here.js').then(({ here }) => { here.socket?.close() })`, nil)
	r.Until("the call once more", `window.sent.filter(s => s.startsWith('Create ')).length === 2`)
	var second string
	if r.Eval(`window.sent.filter(s => s.startsWith('Create '))[1]`, &second); second != "Create default" {
		t.Errorf("The call went out again as %q.", second)
	}
}

// TestAProfileThatGoesAwayTakesItsQuestionWithIt deletes the profile of the window from another window while a question is open.
func TestAProfileThatGoesAwayTakesItsQuestionWithIt(t *testing.T) {
	r := twoProfiles(t)
	r.moves("work")
	r.setting(ticker)
	r.Press("Space")
	r.Until("the question", inDialog)
	client := profilev1connect.NewProfileServiceClient(r.Conn)
	// The server refuses while one of its backups runs, so it is asked until the profile is gone. It answers once every window left.
	r.Allow("400", "409")
	r.Eventually("no profile work", func() bool {
		r.Eval(`import('/webapp/js/link/host.js').then(({ post }) => { post('/icebath.profile.v1.ProfileService/Delete', { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1', 'Icebath-Window': 'f'.repeat(32), 'Icebath-Profile': 'default' }, JSON.stringify({ name: 'work', others: true })) })`, nil)
		time.Sleep(time.Second)
		return !hasProfile(r, client, "work")
	})
	r.See("The profile work is gone. This window works in default now.")
	r.See("Nothing was done.")
	r.Until("no question", `!`+inDialog)
	r.holds("default", ticker, "false")
}

// TestAPageStartsAgainInAnotherProfile leaves a question, a filter and a half-typed value on pages of one profile, each about something the other profile has
// under the same name.
func TestAPageStartsAgainInAnotherProfile(t *testing.T) {
	const overrides = "agent.reasoning_overrides"
	r := twoProfiles(t)
	for _, profile := range []string{"default", "work"} {
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: overrides, Value: `{"model-a": "high"}`, Profile: profile})
	}
	r.setting(overrides)
	r.Until("the entry", row(overrides)+`.innerText.includes('model-a')`)
	r.Reach("Remove model-a")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Remove model-a?')`)
	r.moves("work")
	r.Until("no question", `!`+inDialog)
	r.Until("the page of the other profile", `shown('.set') && !shown('.set.open')`)
	r.Press("Enter")
	r.still()
	for _, profile := range []string{"default", "work"} {
		if v := r.in(profile, overrides); !strings.Contains(v, "model-a") {
			t.Errorf("The entry is gone from %s: %s", profile, v)
		}
	}

	// A filter and an open row.
	r.Press("/")
	r.Type("timeout")
	r.Until("what was found", `shown('.ph h1').innerText === 'Search'`)
	r.moves("default")
	r.Until("a page without the filter", `shown('.set-h input')?.value === '' && shown('.ph h1').innerText !== 'Search'`)

	// A form on a page that does not show at the moment of the switch, and the profiles, which are the same everywhere.
	r.Visit("profiles/work")
	r.Until("the profile", `shown('.dh h2')?.innerText === 'work'`)
	r.Reach("What it is good at")
	r.Type("half a thought")
	r.Visit("general")
	r.Until("the settings", `shown('.set')`)
	r.moves("work")
	r.Visit("profiles/work")
	r.Until("the profile without what was typed", `shown('.dh h2')?.innerText === 'work' && ![...document.querySelectorAll('textarea')].some(e => e.value.includes('half a thought'))`)
	r.moves("default")
	r.Until("the same profile still open", `location.pathname === '/webapp/profiles/work' && shown('.dh h2')?.innerText === 'work'`)
}
