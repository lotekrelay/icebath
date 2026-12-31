package web

import (
	"net/url"
	"strings"
	"testing"
)

// systemViews are the pages and the parts of the System place, with what shows once each is ready.
var systemViews = []struct{ name, path, ready string }{
	{"health", "health", `document.querySelector('.sys-verdict .muted')?.innerText.startsWith('Checked')`},
	{"health-order", "health?show=order", `document.querySelectorAll('.srv').length > 5`},
	{"health-report", "health?tab=report", `document.querySelectorAll('.sys-report section').length > 3`},
	{"health-process", "health?tab=process", `document.querySelectorAll('.sys-gauges > div').length > 1`},
	{"health-support", "health?tab=support", `document.querySelectorAll('.sys-block').length > 1`},
	{"health-settings", "health?tab=settings", `document.querySelector('.set')`},
	{"logs", "logs", `document.querySelectorAll('.sys-log').length > 5`},
	{"logs-telemetry", "logs?tab=telemetry", `document.querySelector('.srv')`},
	{"logs-settings", "logs?tab=settings", `document.querySelector('.set')`},
	{"services", "services", `document.querySelectorAll('.srv').length > 5`},
	{"processes", "services?tab=processes", `document.querySelector('.sys-out pre')?.innerText.length > 3`},
	{"jobs", "services?tab=jobs", `document.querySelector('.empty h3, .srv')`},
	{"storage", "storage", `document.querySelectorAll('.sys-bars > div').length > 5`},
	{"storage-files", "storage?tab=files", `document.querySelector('.grid')`},
	{"storage-prune", "storage?tab=prune", `document.querySelector('.grid tbody tr[data-row]')`},
	{"storage-exports", "storage?tab=exports", `document.querySelectorAll('.opts button').length > 3`},
	{"storage-import", "storage?tab=import", `document.querySelector('.srv, .empty h3')`},
	{"storage-upkeep", "storage?tab=upkeep", `document.querySelectorAll('.sys-strip .facts div').length > 3 && document.querySelectorAll('.srv').length > 5`},
	{"storage-prompt", "storage?tab=prompt", `document.querySelectorAll('.sys-bars > div').length > 3`},
	{"storage-settings", "storage?tab=settings", `document.querySelector('.set')`},
	{"connection", "connection", `document.querySelectorAll('.sys-block').length > 2 && document.querySelector('.sys-route')`},
	{"connection-web", "connection?tab=web", `document.querySelector('.grid tbody tr[data-row]')`},
	{"connection-share", "connection?tab=share", `document.querySelector('.sys-block .empty, .sys-secret')`},
	{"connection-saved", "connection?tab=saved", `document.querySelectorAll('.sys-block').length > 1`},
	{"connection-service", "connection?tab=service", `document.querySelectorAll('.sys-block').length > 1`},
	{"connection-terminal", "connection?tab=terminal", `document.querySelector('.sys-line')`},
	{"connection-settings", "connection?tab=settings", `document.querySelector('.set')`},
	{"programs", "programs", `document.querySelectorAll('.srv').length > 5`},
	{"programs-verify", "programs?tab=verify", `document.querySelectorAll('.sys-block').length > 2`},
	{"programs-history", "programs?tab=history", `document.querySelector('.srv, .empty h3')`},
	{"programs-find", "programs?tab=find", `document.querySelector('form')`},
	{"programs-settings", "programs?tab=settings", `document.querySelector('.set')`},
	{"updates", "updates", `document.querySelector('.sys-hero h2')?.innerText !== 'Reading' && document.querySelector('.kv')`},
	{"updates-remove", "updates?remove=plan", `document.querySelector('.sys-remove .grid tbody tr[data-row]')`},
	{"updates-servers", "updates?tab=servers", `document.querySelector('.grid tbody tr[data-row]')`},
	{"updates-history", "updates?tab=history", `document.querySelector('.srv, .empty h3')`},
	{"updates-settings", "updates?tab=settings", `document.querySelector('.set')`},
	{"backups", "backups", `document.querySelector('.srv, .empty h3')`},
	{"backups-snapshots", "backups?tab=snapshots", `document.querySelector('.srv, .empty h3')`},
	{"backups-databases", "backups?tab=databases", `document.querySelector('.sys-block')`},
	{"backups-import", "backups?tab=import", `document.querySelectorAll('.srv').length > 2`},
	{"backups-settings", "backups?tab=settings", `document.querySelector('.set')`},
}

// onSystem narrows a question about the page to the one that shows, since pages the person left stay in the document.
func onSystem(question string) string {
	return strings.ReplaceAll(question, "document.querySelector", "document.querySelector('.page:not([hidden])').querySelector")
}

// TestSystemLook draws every page and every part of System in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestSystemLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			as.Launch = url.Values{"to": {"health"}}
			as.Prepare = func(r *rig) {
				m.Connect(t, r.Conn)
				storeChats(r)
				setSystem(r, "disk_cleanup.enabled", "true")
				noteFiles(r, map[string]string{"test_parser.py": "test", "notes-research.md": "research"})
				runInBackground(r, m, "Watch the build", agentRuns{text: "i=0; while true; do i=$((i+1)); echo built $i targets; sleep 0.3; done"}, agentRuns{text: "echo ready; cat", pty: true})
			}
			r := open(t, as.options)
			r.Until("the window", onSystem(`document.querySelector('.sys')`))
			r.Press("Escape")
			for _, view := range systemViews {
				r.Visit(view.path)
				r.Within(patience*2, view.name, onSystem(view.ready)+` && !`+onSystem(`document.querySelector('.skel')`))
				r.depict("look-" + as.name + "-" + view.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", view.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", view.name, strings.Join(far, "\n  "))
				}
			}
		})
	}
}
