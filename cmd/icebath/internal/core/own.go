package core

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Terminal is what the window knows about the terminal it draws in, which the server's doctor and status report cannot see.
type Terminal struct {
	// Name is the terminal program, empty when it did not say
	Name string
	// Cols and Rows are the window's size in character cells
	Cols, Rows int
	// Colors is how many colors the terminal shows: "24-bit", "256", "16" or "none"
	Colors string
	// Graphics is how the terminal draws pictures: a protocol name, or empty when it draws them with characters
	Graphics string
	// Releases says the terminal reports key releases, which holding a key to talk needs
	Releases bool
	// Clipboard says the terminal takes text for the clipboard
	Clipboard bool
	// Links says the terminal makes links clickable
	Links bool
}

// terminal keeps the latest terminal capabilities and localized doctor check registration.
type terminal struct {
	mu         sync.Mutex
	held       Terminal
	checksMu   sync.Mutex
	checksLang string
	stopChecks func()
}

// SetTerminal records what the window knows about its terminal, for the doctor checks and the status section the client contributes.
func (a *App) SetTerminal(t Terminal) {
	a.term.mu.Lock()
	a.term.held = t
	a.term.mu.Unlock()
}

// drawn returns what the window last said about its terminal.
func (a *App) drawn() Terminal {
	a.term.mu.Lock()
	defer a.term.mu.Unlock()
	return a.term.held
}

// The smallest window every view fits in.
const (
	colsLeast = 60
	rowsLeast = 16
)

// own returns the status section contributed to reports made for this window.
func (a *App) own() icebath.Own {
	return icebath.Own{
		Sections: a.sections,
	}
}

// ownChecks returns the client's local doctor checks with titles localized in w.
func (a *App) ownChecks(w *lang.Language) icebath.Own {
	return icebath.Own{
		Checks: []icebath.Check{
			{Name: "terminal.display", Title: w.T("Terminal display"), Area: icebath.AreaSystem, Order: 900, Reach: icebath.CheckLocal, Run: a.checkDisplay},
			{Name: "terminal.keys", Title: w.T("Terminal keys"), Area: icebath.AreaSystem, Order: 901, Reach: icebath.CheckLocal, Run: a.checkKeys},
			{Name: "terminal.audio", Title: w.T("Audio on this computer"), Area: icebath.AreaVoice, Order: 900, Reach: icebath.CheckLocal, Run: a.checkAudio},
		},
	}
}

// syncChecks registers or refreshes the client's doctor checks whenever the active language changes.
func (a *App) syncChecks(c *icebath.Client) {
	if c == nil || a.ctx.Err() != nil {
		return
	}
	a.term.checksMu.Lock()
	defer a.term.checksMu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	w := a.Words.Get()
	langID := w.ID()
	if a.term.stopChecks != nil && a.term.checksLang == langID {
		return
	}
	if a.term.stopChecks != nil {
		a.term.stopChecks()
		a.term.stopChecks = nil
		a.term.checksLang = ""
	}
	stop, err := c.Contribute(a.ownChecks(w))
	if err == nil {
		a.term.stopChecks = stop
		a.term.checksLang = langID
	}
}

// checkDisplay reports how well the terminal renders the client.
func (a *App) checkDisplay(context.Context, string) ([]icebath.Finding, error) {
	w := a.Words.Get()
	t := a.drawn()
	var found []icebath.Finding
	switch t.Colors {
	case "24-bit":
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Terminal shows 24-bit color"), Key: "colors"})
	case "":
	default:
		found = append(found, icebath.Finding{Status: icebath.FindingWarn, Text: w.T("Terminal supports limited color"),
			Detail: t.Colors, Key: "colors",
			Fix: w.T("Use a terminal with 24-bit color. If your terminal supports true color without advertising it, set COLORTERM=truecolor before starting icebath.")})
	}
	if t.Cols > 0 && (t.Cols < colsLeast || t.Rows < rowsLeast) {
		found = append(found, icebath.Finding{Status: icebath.FindingWarn, Text: w.T("Terminal window is small"), Key: "size",
			Detail: fmt.Sprintf("%d x %d", t.Cols, t.Rows),
			Fix:    w.T("Make the window at least %d columns wide and %d rows tall.", colsLeast, rowsLeast)})
	}
	if t.Graphics == "" {
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("Images rendered as text"), Key: "graphics"})
	} else {
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Terminal supports inline images"), Detail: t.Graphics, Key: "graphics"})
	}
	return found, nil
}

// checkKeys reports terminal keyboard release and clipboard capabilities.
func (a *App) checkKeys(context.Context, string) ([]icebath.Finding, error) {
	w := a.Words.Get()
	t := a.drawn()
	var found []icebath.Finding
	if t.Releases {
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Terminal reports key releases"), Key: "releases"})
	} else {
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("Terminal does not report key releases"), Key: "releases",
			Fix: w.T("Press the talk key once to start listening and again to stop. A terminal supporting the Kitty keyboard protocol lets you hold the key instead.")})
	}
	if t.Clipboard {
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Clipboard copy supported (OSC 52)"), Key: "clipboard"})
	} else {
		found = append(found, icebath.Finding{Status: icebath.FindingWarn, Text: w.T("Clipboard copy unsupported (OSC 52)"), Key: "clipboard",
			Fix: w.T("Enable clipboard access (OSC 52) in your terminal settings, or use your terminal's native text selection.")})
	}
	return found, nil
}

// checkAudio reports whether this computer has a microphone and a speaker for voice mode.
func (a *App) checkAudio(context.Context, string) ([]icebath.Finding, error) {
	w := a.Words.Get()
	var found []icebath.Finding
	microphones, err := icebath.Microphones()
	switch {
	case err != nil:
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("Could not list microphones"), Detail: err.Error(), Key: "microphone"})
	case len(microphones) == 0:
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("No microphone found"), Key: "microphone",
			Fix: w.T("Connect a microphone to talk to icebath from this computer.")})
	default:
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Microphone found"), Detail: named(microphones), Key: "microphone"})
	}
	speakers, err := icebath.Speakers()
	switch {
	case err != nil:
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("Could not list speakers"), Detail: err.Error(), Key: "speaker"})
	case len(speakers) == 0:
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Text: w.T("No speaker found"), Key: "speaker",
			Fix: w.T("Connect a speaker to hear replies on this computer.")})
	default:
		found = append(found, icebath.Finding{Status: icebath.FindingGood, Text: w.T("Speaker found"), Detail: named(speakers), Key: "speaker"})
	}
	return found, nil
}

// named returns the default device's name, or the first device's name when no device is marked default.
func named(devices []icebath.AudioDevice) string {
	for _, device := range devices {
		if device.Default {
			return device.Name
		}
	}
	return devices[0].Name
}

// sections builds the status section about this window.
func (a *App) sections(context.Context, icebath.Asked) ([]icebath.Section, error) {
	w := a.Words.Get()
	t := a.drawn()
	link := a.Link.Get()
	rows := []icebath.Row{{Label: w.T("Client"), Value: w.T("icebath client on %s", runtime.GOOS)}}
	if name := t.Name; name != "" {
		rows = append(rows, icebath.Row{Label: w.T("Terminal"), Value: name})
	} else if name := os.Getenv("TERM"); name != "" {
		rows = append(rows, icebath.Row{Label: w.T("Terminal"), Value: name})
	}
	if t.Cols > 0 {
		mark := icebath.MarkPlain
		if t.Cols < colsLeast || t.Rows < rowsLeast {
			mark = icebath.MarkWarn
		}
		rows = append(rows, icebath.Row{Label: w.T("Size"), Value: fmt.Sprintf("%d x %d", t.Cols, t.Rows), Mark: mark})
	}
	if t.Colors != "" {
		mark := icebath.MarkGood
		if t.Colors != "24-bit" {
			mark = icebath.MarkWarn
		}
		rows = append(rows, icebath.Row{Label: w.T("Colors"), Value: t.Colors, Mark: mark})
	}
	if t.Graphics != "" {
		rows = append(rows, icebath.Row{Label: w.T("Images"), Value: t.Graphics, Mark: icebath.MarkGood})
	}
	where := w.T("embedded server")
	switch {
	case link.Reach.Server != "" && link.Reach.Local:
		where = w.T("local server at %s", link.Reach.Server)
	case link.Reach.Server != "":
		where = link.Reach.Server
	}
	rows = append(rows, icebath.Row{Label: w.T("Server"), Value: where})
	if link.Reach.Fell != "" {
		rows = append(rows, icebath.Row{Label: w.T("Saved server"), Value: link.Reach.Fell, Mark: icebath.MarkWarn, Notes: []string{link.Reach.Why}})
	}
	rows = append(rows, icebath.Row{Label: w.T("Language"), Value: w.EnglishName()})
	return []icebath.Section{{Name: "terminal", Title: w.T("This window"), Order: 950, Rows: rows}}, nil
}
