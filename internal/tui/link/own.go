package link

import (
	"context"
	"fmt"
	"os"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"
)

// own returns the client's own doctor checks and status section, which report only what this process sees.
func (l *Link) own() icebath.Own {
	return icebath.Own{
		Checks: []icebath.Check{
			{Name: "terminal.display", Title: "Terminal", Area: icebath.AreaSystem, Order: 900, Run: l.checkDisplay},
			{Name: "terminal.settings", Title: "Terminal client settings", Area: icebath.AreaSettings, Order: 900, Run: l.checkFile},
			{Name: "terminal.server", Title: "Terminal client connection", Area: icebath.AreaNetwork, Order: 900, Run: l.checkServer},
			{Name: "terminal.sound", Title: "Microphone and speaker of this computer", Area: icebath.AreaVoice, Order: 900, Run: checkSound},
		},
		Sections: l.sections,
	}
}

func (l *Link) checkDisplay(context.Context, string) ([]icebath.Finding, error) {
	can := l.display.Get()
	if can == (app.Capabilities{}) {
		return []icebath.Finding{{Status: icebath.FindingNote, Key: "display", Text: "The window has not drawn yet"}}, nil
	}
	found := []icebath.Finding{{Status: icebath.FindingGood, Key: "colors", Text: "The terminal shows full color", Detail: can.Name}}
	switch can.ColorProfile {
	case app.ProfileTrueColor:
	case app.ProfileANSI256, app.ProfileANSI16:
		found[0] = icebath.Finding{Status: icebath.FindingNote, Key: "colors", Text: "The terminal shows fewer colors than the client uses",
			Detail: colors(can.ColorProfile), Fix: "Colors are matched to the nearest one. Set COLORTERM=truecolor when the terminal has full color."}
	default:
		found[0] = icebath.Finding{Status: icebath.FindingNote, Key: "colors", Text: "The terminal shows no color", Detail: can.Name}
	}
	if !can.OSC52 {
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Key: "clipboard",
			Text: "The terminal does not say it lets programs use the clipboard",
			Fix:  "Text copied here may stay in this window. Allow OSC 52 clipboard access in the terminal's settings."})
	}
	if !can.KittyKeyboard {
		found = append(found, icebath.Finding{Status: icebath.FindingNote, Key: "keyboard",
			Text: "The terminal cannot tell every key combination apart",
			Fix:  "Shift+Enter may arrive as Enter. A terminal with the Kitty keyboard protocol tells them apart."})
	}
	return found, nil
}

func colors(profile app.ColorProfile) string {
	switch profile {
	case app.ProfileTrueColor:
		return "Full color"
	case app.ProfileANSI256:
		return "256 colors"
	case app.ProfileANSI16:
		return "16 colors"
	}
	return "No color"
}

func (l *Link) checkFile(context.Context, string) ([]icebath.Finding, error) {
	l.kept.mu.Lock()
	defer l.kept.mu.Unlock()
	if l.kept.err != nil {
		return []icebath.Finding{{Status: icebath.FindingWarn, Key: "file", Text: "The client's own settings file cannot be used",
			Detail: l.kept.path, Fix: "What you choose here is forgotten when the window closes. Repair or remove the file: " + l.kept.err.Error()}}, nil
	}
	return []icebath.Finding{{Status: icebath.FindingGood, Key: "file", Text: "The client's own settings file is in order", Detail: l.kept.path}}, nil
}

func (l *Link) checkServer(context.Context, string) ([]icebath.Finding, error) {
	here := l.Here()
	switch {
	case here.Reach.Fell != "":
		return []icebath.Finding{{Status: icebath.FindingWarn, Key: "fell", Text: "The window uses another server than the profile saved",
			Detail: here.Reach.Fell, Fix: here.Reach.Why}}, nil
	case !here.Connected:
		return []icebath.Finding{{Status: icebath.FindingWarn, Key: "lost", Text: "The window lost its server and is connecting again", Fix: here.Trouble}}, nil
	}
	return []icebath.Finding{{Status: icebath.FindingGood, Key: "server", Text: "The window reaches its server", Detail: where(here)}}, nil
}

func where(here Server) string {
	if here.Reach.Server == "" {
		return "inside this program"
	}
	return here.Reach.Server
}

// checkSound lists the sound devices of this computer. It opens neither, so it says what is there rather than whether it works.
func checkSound(context.Context, string) ([]icebath.Finding, error) {
	list := func(key, one string, devices []icebath.AudioDevice, err error) icebath.Finding {
		switch {
		case err != nil:
			return icebath.Finding{Status: icebath.FindingNote, Key: key, Text: "This computer's " + one + " cannot be listed", Fix: err.Error()}
		case len(devices) == 0:
			return icebath.Finding{Status: icebath.FindingNote, Key: key, Text: "This computer has no " + one}
		}
		return icebath.Finding{Status: icebath.FindingGood, Key: key, Text: "This computer has a " + one, Detail: fmt.Sprint(len(devices), " found")}
	}
	microphones, heard := icebath.Microphones()
	speakers, played := icebath.Speakers()
	return []icebath.Finding{list("microphone", "microphone", microphones, heard), list("speaker", "speaker", speakers, played)}, nil
}

// sections reports the client itself in the status report.
func (l *Link) sections(_ context.Context, ask icebath.Asked) ([]icebath.Section, error) {
	const name = "terminal"
	if ask.Section != "" && ask.Section != name {
		return nil, nil
	}
	here, can := l.Here(), l.display.Get()
	version := l.version
	if version == "" {
		version = "development build"
	}
	server := icebath.Row{Label: "Server", Value: where(here), Mark: icebath.MarkGood}
	if here.Reach.Fell != "" {
		server.Mark, server.Notes = icebath.MarkWarn, []string{here.Reach.Why}
	}
	rows := []icebath.Row{
		{Label: "Version", Value: version},
		{Label: "Terminal", Value: strings.TrimSpace(can.Name + " " + os.Getenv("TERM"))},
		{Label: "Colors", Value: colors(can.ColorProfile)},
		server,
		{Label: "Settings file", Value: l.kept.path},
	}
	select {
	case <-l.ready:
		rows = append(rows, icebath.Row{Label: "This computer for remote agents", Value: l.client.DeviceMode()})
	default:
	}
	return []icebath.Section{{Name: name, Title: "Terminal client", Order: 900, Rows: rows}}, nil
}
