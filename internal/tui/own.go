package tui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// own returns the client's additions to the server's reports: terminal checks for the doctor, and a section about the client for
// the status report.
func (p *program) own() icebath.Own {
	return icebath.Own{
		Checks: []icebath.Check{
			{Name: "terminal.colors", Title: "Terminal colors", Area: icebath.AreaSystem, Order: 900, Run: p.checkColors},
			{Name: "terminal.clipboard", Title: "Terminal clipboard", Area: icebath.AreaSystem, Order: 901, Run: p.checkClipboard},
			{Name: "terminal.input", Title: "Terminal input", Area: icebath.AreaSystem, Order: 902, Run: p.checkInput},
		},
		Sections: p.sections,
	}
}

// capabilities returns the terminal's capabilities. It returns false when the program has no terminal yet.
func (p *program) capabilities() (app.Capabilities, bool) {
	if p.root == nil {
		return app.Capabilities{}, false
	}
	return p.root.Capabilities(), true
}

// checkColors reports how many colors the terminal shows.
func (p *program) checkColors(context.Context, string) ([]icebath.Finding, error) {
	caps, ok := p.capabilities()
	if !ok {
		return nil, nil
	}
	switch caps.ColorProfile {
	case app.ProfileTrueColor:
		return []icebath.Finding{{Status: icebath.FindingGood, Text: "The terminal shows all colors", Key: "colors"}}, nil
	case app.ProfileANSI256:
		return []icebath.Finding{{
			Status: icebath.FindingNote, Text: "The terminal shows 256 colors", Key: "colors",
			Fix: "icebath uses the closest available color. A terminal with true color shows the exact colors.",
		}}, nil
	case app.ProfileANSI16:
		return []icebath.Finding{{
			Status: icebath.FindingWarn, Text: "The terminal shows 16 colors", Key: "colors",
			Fix: "Surfaces and syntax colors are coarse. Use a terminal with 256 colors or true color, or set COLORTERM=truecolor if yours supports true color.",
		}}, nil
	}
	return []icebath.Finding{{
		Status: icebath.FindingWarn, Text: "The terminal does not show colors", Key: "colors",
		Fix: "Selections and states are hard to tell apart. Unset NO_COLOR, or use a terminal with colors.",
	}}, nil
}

// checkClipboard reports whether the program can copy text.
func (p *program) checkClipboard(context.Context, string) ([]icebath.Finding, error) {
	caps, ok := p.capabilities()
	if !ok {
		return nil, nil
	}
	if caps.OSC52 {
		return []icebath.Finding{{Status: icebath.FindingGood, Text: "The terminal can copy text to the clipboard", Key: "clipboard"}}, nil
	}
	return []icebath.Finding{{
		Status: icebath.FindingNote, Text: "The terminal does not allow clipboard access", Key: "clipboard",
		Fix: "Copied text stays inside icebath. Turn on clipboard access (OSC 52) in the terminal, or in tmux with set -g set-clipboard on.",
	}}, nil
}

// checkInput reports how well the terminal supports the keyboard and the mouse.
func (p *program) checkInput(context.Context, string) ([]icebath.Finding, error) {
	caps, ok := p.capabilities()
	if !ok {
		return nil, nil
	}
	var all []icebath.Finding
	if caps.KittyKeyboard {
		all = append(all, icebath.Finding{Status: icebath.FindingGood, Text: "The terminal distinguishes every key", Key: "keys"})
	} else {
		all = append(all, icebath.Finding{
			Status: icebath.FindingNote, Text: "The terminal does not distinguish every key", Key: "keys",
			Fix: "Shift+Enter starts a new line only if the terminal reports it. Ctrl+J always starts a new line.",
		})
	}
	if !caps.MouseSGR {
		all = append(all, icebath.Finding{
			Status: icebath.FindingNote, Text: "The terminal reports the mouse only in its first 223 columns", Key: "mouse",
		})
	}
	return all, nil
}

// sections builds the status report's section about this client.
func (p *program) sections(_ context.Context, ask icebath.Asked) ([]icebath.Section, error) {
	rows := []icebath.Row{
		{Label: "Client", Value: "icebath terminal client"},
		{Label: "Computer", Value: runtime.GOOS + " " + runtime.GOARCH},
		{Label: "Folder", Value: p.folder},
		{Label: "Language", Value: kit.Language().ID()},
		{Label: "Idle", Value: kit.Span(time.Since(time.Unix(0, p.input.Load())).Round(time.Second))},
	}
	if caps, ok := p.capabilities(); ok {
		colors := map[app.ColorProfile]string{
			app.ProfileTrueColor: "All colors", app.ProfileANSI256: "256 colors", app.ProfileANSI16: "16 colors",
			app.ProfileNone: "No colors", app.ProfilePlain: "Plain text",
		}
		rows = append(rows,
			icebath.Row{Label: "Terminal", Value: kit.Or(caps.Name, os.Getenv("TERM"), "Unknown")},
			icebath.Row{Label: "Colors", Value: kit.Or(colors[caps.ColorProfile], "Unknown")},
			icebath.Row{Label: "Pictures", Value: yesNo(caps.SupportsPixels())},
			icebath.Row{Label: "Clipboard", Value: yesNo(caps.OSC52)},
		)
		if size := p.root.Screen(); size != nil {
			rows = append(rows, icebath.Row{Label: "Size", Value: fmt.Sprintf("%d by %d cells", size.W, size.H)})
		}
	}
	if p.env != nil {
		reach := p.env.Client.Reach()
		server := kit.Or(reach.Server, "Inside this program")
		rows = append(rows, icebath.Row{Label: "Server", Value: server})
		if reach.Fell != "" {
			rows = append(rows, icebath.Row{Label: "Saved server", Value: reach.Fell, Mark: 0, Notes: []string{reach.Why}})
		}
	}
	return []icebath.Section{{Name: "client", Title: "This client", Order: 950, Rows: rows}}, nil
}

func yesNo(yes bool) string {
	if yes {
		return "Yes"
	}
	return "No"
}
