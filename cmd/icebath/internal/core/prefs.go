package core

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lotekrelay/icebath/v2/pkg/fsx"
)

// Prefs are the terminal client's own settings, which it keeps on this computer and no server ever sees.
type Prefs struct {
	// Mode is the color mode: "auto" follows the terminal, "dark" and "light" keep one
	Mode string `json:"mode,omitempty"`
	// Accent is the accent color's name
	Accent string `json:"accent,omitempty"`
	// Compact draws with less space between things
	Compact bool `json:"compact,omitempty"`
	// Sidebar says whether the session list shows beside the conversation: "on", "off", or empty to show it when the window is wide
	Sidebar string `json:"sidebar,omitempty"`
	// Details shows the session's tasks, agents and processes beside the conversation
	Details bool `json:"details,omitempty"`
	// Archived lists archived sessions too
	Archived bool `json:"archived,omitempty"`
	// Reasoning shows the model's reasoning unfolded
	Reasoning bool `json:"reasoning,omitempty"`
	// Language is the language the window chose for itself, empty to follow the profile
	Language string `json:"language,omitempty"`
	// Still turns animations off
	Still bool `json:"still,omitempty"`
	// Microphone and Speaker select the input and output devices the window uses on this computer, empty to let the system choose
	Microphone string `json:"microphone,omitempty"`
	Speaker    string `json:"speaker,omitempty"`
}

// folder is where the client keeps its own files inside this computer's settings folder.
const folder = "tui"

// kept returns the path to the client's own file called name, empty when this computer's settings folder is unknown.
func kept(home, name string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, folder, name)
}

// loadPrefs reads the client's settings, and returns the defaults when none are kept.
func loadPrefs(home string) Prefs {
	prefs := Prefs{Mode: "auto"}
	if path := kept(home, "prefs.json"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &prefs)
		}
	}
	if prefs.Mode == "" {
		prefs.Mode = "auto"
	}
	return prefs
}

// SetPrefs updates the client's local preferences and persists them atomically.
func (a *App) SetPrefs(change func(*Prefs)) {
	a.files.Lock()
	defer a.files.Unlock()
	var next Prefs
	a.Prefs.Update(func(p Prefs) Prefs {
		change(&p)
		next = p
		return p
	})
	if path := kept(a.Home, "prefs.json"); path != "" {
		if data, err := json.MarshalIndent(next, "", "  "); err == nil {
			_ = write(path, append(data, '\n'))
		}
	}
}

// write keeps data in the client's own file path, readable by this account only.
func write(path string, data []byte) error {
	return fsx.Write(path, data, 0o600)
}

// places maps a profile and a working folder to the session the window showed there last.
type places map[string]string

// place is the key in places for the window's profile and folder.
func (a *App) place() string {
	return a.Profile() + "\x00" + a.Folder
}

// last returns the session shown last in this profile and folder, or empty if none is stored.
func (a *App) last() string {
	path := kept(a.Home, "places.json")
	if path == "" {
		return ""
	}
	a.files.Lock()
	defer a.files.Unlock()
	held := places{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &held)
	}
	return held[a.place()]
}

// placesKept is how many last sessions the client remembers, one per profile and folder.
const placesKept = 256

// remember saves id as the last session shown in this profile and folder.
func (a *App) remember(id string) {
	path := kept(a.Home, "places.json")
	if path == "" || a.Profile() == "" {
		return
	}
	here := a.place()
	a.files.Lock()
	defer a.files.Unlock()
	held := places{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &held)
	}
	if held[here] == id {
		return
	}
	if id == "" {
		delete(held, here)
	} else {
		held[here] = id
	}
	if len(held) > placesKept {
		keys := make([]string, 0, len(held))
		for key := range held {
			if key != here {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys[:len(held)-placesKept] {
			delete(held, key)
		}
	}
	if data, err := json.Marshal(held); err == nil {
		_ = write(path, data)
	}
}

// historyKept is how many sent messages the client keeps for recall.
const historyKept = 500

// History returns the messages sent from this computer, oldest first.
func (a *App) History() []string {
	a.files.Lock()
	defer a.files.Unlock()
	return readHistory(a.Home)
}

func readHistory(home string) []string {
	path := kept(home, "history.jsonl")
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scanner.Scan() {
		var text string
		if json.Unmarshal(scanner.Bytes(), &text) == nil && text != "" {
			lines = append(lines, text)
		}
	}
	return lines
}

// Recall records text as the most recent sent message for arrow-key recall.
func (a *App) Recall(text string) {
	text = strings.TrimSpace(text)
	path := kept(a.Home, "history.jsonl")
	if path == "" || text == "" {
		return
	}
	a.files.Lock()
	defer a.files.Unlock()
	lines := readHistory(a.Home)
	lines = slices.DeleteFunc(lines, func(line string) bool { return line == text })
	lines = append(lines, text)
	if len(lines) > historyKept {
		lines = lines[len(lines)-historyKept:]
	}
	var out strings.Builder
	for _, line := range lines {
		if data, err := json.Marshal(line); err == nil {
			out.Write(data)
			out.WriteByte('\n')
		}
	}
	_ = write(path, []byte(out.String()))
}
