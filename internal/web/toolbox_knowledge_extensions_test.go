package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/extensionsdk"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
)

// knowledgeProbeBy names the variable that makes the test binary run as the extension of these tests. The extension's entry is a script that sets it.
const knowledgeProbeBy = "ICEBATH_WEB_TEST_EXTENSION"

func init() {
	switch os.Getenv(knowledgeProbeBy) {
	case "":
		return
	case "broken":
		extensionsdk.Register(func(extensionsdk.Host) error { return errors.New("The probe has no needle.") })
	default:
		extensionsdk.Register(knowledgeProbe)
	}
	extensionsdk.Main()
	os.Exit(0)
}

type knowledgeState struct {
	Shows string   `json:"shows"`
	Keys  []string `json:"keys"`
	Beats int      `json:"beats"`
}

func knowledgePicture() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 48))
	for y := range 48 {
		for x := range 96 {
			img.Set(x, y, color.RGBA{uint8(40 + x), uint8(90 + 2*y), 200, 255})
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

// knowledgeProbe registers a widget that takes keys and draws whatever a hostile one would, and one that ticks.
func knowledgeProbe(host extensionsdk.Host) error {
	_, err := host.Register(extensionsdk.Widget[knowledgeState]{
		ID: "probe", Help: "Shows what it was given", Usage: "[what to show]", Mode: extensionsdk.ModeModal,
		Open: func(_ context.Context, argument string) (knowledgeState, bool, error) {
			if argument == "refuse" {
				return knowledgeState{}, false, errors.New("The probe cannot show that.")
			}
			return knowledgeState{Shows: argument}, argument != "", nil
		},
		Input: func(_ context.Context, s knowledgeState, key extensionsdk.Key) (knowledgeState, bool, error) {
			switch {
			case key.Name == "f2":
				return s, true, errors.New("The probe lost its needle.")
			case key.Name == "f9":
				_, err := host.Broadcast(context.Background(), "measured", map[string]any{"depth": 42, "note": "<b>bold</b>"})
				return s, true, err
			case key.Name == "f10":
				return s, false, nil
			case key.Paste:
				s.Keys = append(s.Keys, "paste("+strings.ReplaceAll(key.Text, "\n", "|")+")")
			default:
				name := key.Name
				if key.Ctrl {
					name = "ctrl+" + name
				}
				if key.Shift {
					name = "shift+" + name
				}
				s.Keys = append(s.Keys, name)
			}
			return s, true, nil
		},
		Render: func(_ context.Context, f extensionsdk.WidgetFrame[knowledgeState]) ([]extensionsdk.Line, error) {
			if f.State.Shows == "hostile" {
				lines := []extensionsdk.Line{
					{{Text: `<img src=x onerror="window.owned=1"><script>window.owned=1</script><b id="stolen">bold</b>`}},
					{{Text: "\x1b[2J\x1b]0;owned\x07 one\r\ntwo\x00three \u202eright to left"}},
					{{Text: `" style="position:fixed;inset:0" onclick="window.owned=1`, Role: 99}},
					{{Text: strings.Repeat("wide ", 4000)}},
					extensionsdk.PictureLine([]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="window.owned=1"><script>window.owned=1</script></svg>`)),
				}
				for i := range 3000 {
					lines = append(lines, extensionsdk.Line{{Text: fmt.Sprint("line ", i)}})
				}
				return lines, nil
			}
			return []extensionsdk.Line{
				{{Text: "Showing ", Role: extensionsdk.RoleMuted}, {Text: f.State.Shows, Role: extensionsdk.RolePrimary, Bold: true}, {Text: fmt.Sprintf("  at %d by %d", f.Cols, f.Rows), Role: extensionsdk.RoleLabel}},
				{{Text: "accent ", Role: extensionsdk.RoleAccent, Underline: true}, {Text: "fine ", Role: extensionsdk.RoleOK}, {Text: "careful ", Role: extensionsdk.RoleWarn}, {Text: "wrong", Role: extensionsdk.RoleError, Italic: true}},
				extensionsdk.PictureLine(knowledgePicture()),
				{{Text: "Keys: " + strings.Join(f.State.Keys, " ")}},
			}, nil
		},
	})
	if err != nil {
		return err
	}
	if _, err := host.Register(extensionsdk.IdleTask{Name: "sort", About: "Sorts what it measured", Every: 24 * time.Hour, Idle: time.Hour, Run: func(context.Context, extensionsdk.IdleRun) (string, error) { return "Sorted.", nil }}); err != nil {
		return err
	}
	_, err = host.Register(extensionsdk.Widget[knowledgeState]{
		ID: "beat", Help: "Counts its own ticks", Refresh: 200 * time.Millisecond,
		Open: func(context.Context, string) (knowledgeState, bool, error) { return knowledgeState{}, true, nil },
		Tick: func(_ context.Context, s knowledgeState) (knowledgeState, error) { s.Beats++; return s, nil },
		Render: func(_ context.Context, f extensionsdk.WidgetFrame[knowledgeState]) ([]extensionsdk.Line, error) {
			return []extensionsdk.Line{{{Text: fmt.Sprint("beat ", f.State.Beats)}}}, nil
		},
	})
	return err
}

// knowledgeExtension writes an extension whose program is this test binary, and returns its folder.
func knowledgeExtension(r *rig, name, version, runs, more string) string {
	r.t.Helper()
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(r.Dir), "sources", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	manifest := "format: 1\nname: " + name + "\ntitle: " + strings.ToUpper(name[:1]) + name[1:] + "\nversion: " + version + "\ndescription: Measures what a client does with a widget.\nauthor: The tests\nlicense: MIT\nruntime: program\nentry: [run.sh]\n" + more
	script := "#!/bin/sh\n" + knowledgeProbeBy + "=" + runs + " exec '" + self + "'\n"
	for file, text := range map[string]string{"extension.yaml": manifest, "run.sh": script} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o700); err != nil {
			r.t.Fatal(err)
		}
	}
	return dir
}

// knowledgeInstalls puts an extension into the profile without the window.
func knowledgeInstalls(r *rig, dir string) {
	r.t.Helper()
	c := extensionsv1connect.NewExtensionServiceClient(r.Conn)
	review := ask(r, c.Inspect, &extensionsv1.InspectRequest{Source: dir})
	ask(r, c.Install, &extensionsv1.InstallRequest{Token: review.GetToken(), Anyway: review.GetDangerous()})
}

// knowledgeListed returns the extension called name as the server lists it, nil when there is none.
func knowledgeListed(r *rig, name string) *extensionsv1.Extension {
	r.t.Helper()
	for _, e := range ask(r, extensionsv1connect.NewExtensionServiceClient(r.Conn).List, &extensionsv1.ListRequest{}).GetExtensions() {
		if e.GetName() == name {
			return e
		}
	}
	return nil
}

// TestToolboxKnowledgeExtension reviews an extension from a folder, installs it with the value it needs, turns it off and on, reviews an update that asks
// for more, and removes it. One that does not start says why.
func TestToolboxKnowledgeExtension(t *testing.T) {
	r := open(t, options{Path: "extensions"})
	r.Until("the empty page", knowledgePage+`?.innerText.includes('No extension yet')`)
	r.Press("Escape")
	r.Shot("extensions-empty")
	knowledgeRefuses(r, "400 (Bad Request)", "icebath.extensions.v1.ExtensionService/Inspect")
	dir := knowledgeExtension(r, "probe", "1.0.0", "well", "needs:\n  - name: PROBE_TOKEN\n    about: The token of the probe.\n    secret: true\ngrants:\n  net: [api.example.test]\n")
	r.Press("n")
	r.Until("the field", `document.activeElement.matches('.dialog input')`)
	r.Type("/nowhere/at/all")
	r.Press("Enter")
	r.Until("the refusal, with the text kept", `document.querySelector('.dialog .outcome.bad, .dialog .e') && document.querySelector('.dialog input').value === '/nowhere/at/all'`)
	r.Shot("extensions-refused")
	r.ReachBack("Where it is")
	r.Clear()
	r.Type(dir)
	r.Press("Enter")
	r.Until("the gate", `document.querySelector('.dialog .gate')`)
	r.Until("what it asks for", `document.querySelector('.dialog .gate').innerText.includes('api.example.test') && document.querySelector('.dialog .gate').innerText.includes('native program')`)
	r.Shot("extensions-review")
	if knowledgeListed(r, "probe") != nil {
		t.Fatal("It was installed before the person said so.")
	}
	r.Reach("PROBE_TOKEN")
	r.Type("probe-secret-value")
	r.Reach("Install it")
	r.Press("Enter")
	r.Eventually("it installed and running", func() bool { return knowledgeListed(r, "probe").GetRunning() })
	r.Until("the end", `document.activeElement.innerText === 'Close'`)
	r.Shot("extensions-installed")
	r.Press("Enter")
	r.Until("it beside the list", knowledgePage+`.querySelector('.dh h2')?.innerText === 'Probe'`)
	if r.Shows("probe-secret-value") || len(knowledgeListed(r, "probe").GetMissing()) > 0 {
		t.Fatal("The value is shown, or it was not saved.")
	}
	r.Shot("extensions-detail")
	r.Reach("Probe")
	r.Press("o")
	r.Eventually("it off", func() bool { return !knowledgeListed(r, "probe").GetOn() })
	r.Until("the word for it", knowledgePage+`.querySelector('.dh .st').innerText.toLowerCase().includes('off')`)
	r.Press("o")
	r.Eventually("it running again", func() bool { return knowledgeListed(r, "probe").GetRunning() })

	knowledgeExtension(r, "probe", "2.0.0", "well", "needs:\n  - name: PROBE_TOKEN\n    about: The token of the probe.\n    secret: true\ngrants:\n  net: [api.example.test, more.example.test]\n")
	r.Press("a")
	r.Until("what the update of all leaves out", `document.querySelector('.dialog')?.innerText.includes('Left out') || document.querySelector('.dialog')?.innerText.includes('These can be updated now')`)
	r.Shot("extensions-update-all")
	if r.Has(`.dialog .btn.go`) {
		r.Reach("Update these")
		r.Press("Enter")
		r.Until("how it went", `document.querySelector('.dialog').innerText.includes('needs your review')`)
		r.Shot("extensions-update-all-done")
	}
	if knowledgeListed(r, "probe").GetVersion() != "1.0.0" {
		t.Fatal("An update that asks for more went in without a review.")
	}
	r.Reach("Review it")
	r.Press("Enter")
	r.Until("the review of the update", `document.querySelector('.dialog .gate')?.innerText.includes('It asks for more than the version you have')`)
	r.Shot("extensions-widened")
	r.Reach("Update it")
	r.Press("Enter")
	r.Eventually("the new version", func() bool { return knowledgeListed(r, "probe").GetVersion() == "2.0.0" })
	r.Until("the end", `document.activeElement.innerText === 'Close'`)
	r.Press("Enter")

	knowledgeInstalls(r, knowledgeExtension(r, "faulty", "1.0.0", "broken", ""))
	r.Visit("extensions/faulty")
	r.Until("why it failed", knowledgePage+`.querySelector('.note.need')?.innerText.includes('The probe has no needle')`)
	r.Shot("extensions-failed")

	r.Visit("extensions/probe")
	r.Until("the probe", knowledgePage+`.querySelector('.dh h2')?.innerText === 'Probe'`)
	r.Reach("Remove")
	r.Press("Enter")
	r.See("Delete its data and settings too")
	r.Shot("extensions-remove")
	r.Reach("Remove it")
	r.Press("Enter")
	r.Eventually("it gone", func() bool { return knowledgeListed(r, "probe") == nil })
}

// TestToolboxKnowledgeWidget opens widgets of an extension: with roles and a picture, with keys and a paste, with everything a hostile one would draw,
// by the server's own action, and with an argument it refuses. It leaves with its extension.
func TestToolboxKnowledgeWidget(t *testing.T) {
	r := open(t, options{Path: "extensions?tab=widgets", Prepare: func(r *rig) { knowledgeInstalls(r, knowledgeExtension(r, "probe", "1.0.0", "well", "")) }})
	knowledgeRefuses(r, "400 (Bad Request)", "icebath.extensions.v1.WidgetService/Press")
	canvas := knowledgePage + `.querySelector('.widget-canvas')`
	r.Until("the widgets", knowledgePage+`.innerText.includes('/probe') && `+knowledgePage+`.innerText.includes('/weather')`)
	r.Press("Escape")
	r.Visit("extensions?tab=widgets&widget=probe/probe")
	r.Until("what it takes", knowledgePage+`.querySelector('.d label')?.innerText === '[what to show]'`)
	r.Shot("widgets-list")

	// Without an argument the widget says what it takes, and that becomes a field.
	r.Reach("Open it")
	r.Press("Enter")
	r.See("Usage: /probe [what to show]")
	r.Until("the field", `document.activeElement.matches('.d input')`)
	r.Type("the north")
	r.Press("Enter")
	r.Until("it open", canvas+`?.innerText.includes('Showing the north')`)
	r.Until("its keys", `document.activeElement.matches('.widget-keys')`)
	r.Until("its picture", canvas+`.querySelector('img')?.naturalWidth === 96 && `+canvas+`.querySelector('img').src.startsWith('blob:')`)
	r.Until("its roles", canvas+`.querySelector('.primary.b') && `+canvas+`.querySelector('.ok') && `+canvas+`.querySelector('.error.i')`)
	r.Shot("widget-open")

	// Every key is the widget's, also those the page around it uses.
	r.Press("n", "/", "Escape", "Tab", "ArrowDown", "Shift+Tab", "?")
	r.Type("Q")
	r.Until("the keys", canvas+`.innerText.includes('n / esc tab down shift+tab')`)
	if r.Has(".dialog") || r.Has(".pal") {
		t.Fatal("A key of the widget reached the page.")
	}
	r.Eval(`(() => { const d = new DataTransfer(); d.setData('text/plain', 'two\nlines'); document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: d, bubbles: true, cancelable: true })) })()`, nil)
	r.Until("the paste as one key", canvas+`.innerText.includes('paste(two|lines)')`)
	r.Press("F2")
	r.Until("the failure, with the last view kept", knowledgePage+`.querySelector('.widget .note.warn')?.innerText.includes('lost its needle') && `+canvas+`.innerText.includes('paste(two|lines)')`)
	r.Press("z")
	r.Until("it working again", canvas+`.innerText.trim().endsWith('z') && !`+knowledgePage+`.querySelector('.widget .note.warn')`)
	var before string
	r.Eval(canvas+`.innerText`, &before)
	r.Size(1000, 700)
	r.Until("another size", canvas+`.innerText !== `+quoted(before))
	r.Size(1440, 900)
	r.Press("Ctrl+]")
	r.Until("the keyboard back", `document.activeElement.innerText === 'Close it'`)
	r.Press("n")
	r.See("Install an extension")
	r.Press("Escape")
	r.Reach("Keys for Shows what it was given.")
	r.Press("F10")
	r.Until("it closed itself", `!shown('.widget')`)

	var tall int
	r.Eval(`document.documentElement.scrollHeight`, &tall)

	// Hostile text is text, and what is too much is cut.
	r.Visit("extensions/probe/probe?open=hostile")
	r.Until("it", canvas+`?.innerText.includes('onerror=')`)
	r.Shot("widget-hostile")
	var wrong []string
	r.Eval(`(() => {
	  const c = `+canvas+`, out = [], box = c.closest('.widget-box').getBoundingClientRect()
	  if (window.owned) out.push('It ran a script')
	  if (c.querySelector('script,b,svg,iframe,a,[style],[onclick],[id]')) out.push('It made elements of its own')
	  if (c.querySelector('img')) out.push('It drew an SVG')
	  if (/[\u0000-\u0009\u000b-\u001f\u202e]/.test(c.textContent)) out.push('It kept control characters')
	  if (c.children.length > 601) out.push('It drew ' + c.children.length + ' lines')
	  if (document.title.includes('owned')) out.push('It named the window')
	  if (document.documentElement.scrollWidth > innerWidth || document.documentElement.scrollHeight > `+strconv.Itoa(tall)+`) out.push('It made the page larger')
	  for (const [x, y] of [[box.left + 5, box.top - 8], [box.left - 8, box.top + 30], [box.right / 2, 20]]) if (document.elementFromPoint(x, y)?.closest('.widget-canvas')) out.push('It covers the page at ' + x + ', ' + y)
	  return out
	})()`, &wrong)
	if len(wrong) > 0 {
		t.Errorf("A hostile widget got through:\n  %s", strings.Join(wrong, "\n  "))
	}
	r.Press("Ctrl+]")

	r.Visit("extensions/probe/beat")
	r.Until("it tick", canvas+`?.innerText.includes('beat 3')`)

	// The server's own action, as the answer to the widget's slash command, leads to it with the argument.
	r.Visit("tools")
	r.Until("another page", `location.pathname === '/webapp/tools'`)
	r.Eval(`Promise.all([import('/webapp/js/link/act.js'), import('/webapp/js/link/outcome.js'), import('/webapp/js/gen/plugins_agent.js'), import('/webapp/js/shell/nav.js')]).then(([{ act }, { did }, { AgentService }, { perform }]) =>
	  act('Run the command', () => AgentService.Command({ line: '/probe over there' }), (a) => { window.action = a.uiAction; window.went = perform(a.uiAction); return did() }).run()).then(() => {})`, nil)
	r.Until("the action", `window.went === true`)
	r.Until("the widget with its argument", canvas+`?.innerText.includes('Showing over there')`)

	ask(r, extensionsv1connect.NewExtensionServiceClient(r.Conn).Turn, &extensionsv1.TurnRequest{Name: "probe", On: false})
	r.Until("it closed with its extension", `!shown('.widget') && `+knowledgePage+`.innerText.includes('turned off, stopped or removed')`)
	r.Shot("widget-gone")
}

// TestToolboxKnowledgeIdleAndEvents pauses a task an extension runs while nothing happens, and shows an event an extension sends as it arrives.
func TestToolboxKnowledgeIdleAndEvents(t *testing.T) {
	r := open(t, options{Path: "extensions?tab=idle", Prepare: func(r *rig) { knowledgeInstalls(r, knowledgeExtension(r, "probe", "1.0.0", "well", "")) }})
	r.Until("the task", knowledgePage+`.querySelector('.grid tbody tr')?.innerText.includes('probe: sort')`)
	r.Press("Escape")
	r.Shot("extensions-idle")
	r.Reach("Run sort")
	r.Press("Space")
	r.Eventually("it paused", func() bool {
		all := ask(r, extensionsv1connect.NewExtensionServiceClient(r.Conn).IdleTasks, &extensionsv1.IdleTasksRequest{}).GetTasks()
		return len(all) == 1 && all[0].GetPaused()
	})
	r.Until("the word for it", knowledgePage+`.querySelector('.grid tbody tr').innerText.includes('paused')`)
	r.Visit("extensions?tab=events")
	r.Until("that it listens", knowledgePage+`.innerText.includes('Nothing was sent yet')`)
	widgets := extensionsv1connect.NewWidgetServiceClient(r.Conn)
	opened := ask(r, widgets.Open, &extensionsv1.OpenWidgetRequest{Extension: "probe", Id: "probe", Argument: "it"})
	ask(r, widgets.Press, &extensionsv1.PressWidgetRequest{Extension: "probe", Id: "probe", State: opened.GetState().GetState(), Key: &protocolv1.Key{Name: "f9"}})
	r.Until("the event, as text", knowledgePage+`.querySelector('.grid tbody tr')?.innerText.includes('measured') && `+knowledgePage+`.querySelector('.payload').innerText.includes('<b>bold</b>') && !`+knowledgePage+`.querySelector('.payload b')`)
	r.Shot("extensions-events")
}
