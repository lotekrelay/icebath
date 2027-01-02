package keys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/state"
)

// Canonical Icebath TUI command identifiers resolved through [component.KeyBindings].
// Never hardcode key strings in UI components; reference these IDs and format hints via [Hint] or [CompactHint].
const (
	CmdPalette       = "icebath.palette"
	CmdBack          = "icebath.back"
	CmdNotifications = "icebath.notifications"
	CmdSessions      = "icebath.sessions"
	CmdModels        = "icebath.models"
	CmdNewChat       = "icebath.new-chat"
	CmdVoice         = "icebath.voice"
	CmdDictate       = "icebath.dictate"
	CmdTheme         = "icebath.theme"
	CmdEmergencyStop = "icebath.emergency-stop"
	CmdShortcuts     = "icebath.shortcuts"
	CmdQuit          = "icebath.quit"
)

// Spec describes one bindable command or editor action in Icebath TUI.
type Spec struct {
	ID           string
	Label        string
	Description  string
	Group        string
	Default      []string
	Global       bool
	AllowInInput bool
}

// Catalog lists every bindable Icebath shell command and Matrix editor/stream action in display order.
var Catalog = []Spec{
	// Navigation
	{ID: CmdPalette, Label: "Command palette", Description: "Jump to canvases, settings, sessions, or commands", Group: "Navigation", Default: []string{"ctrl+k"}, Global: true, AllowInInput: true},
	{ID: CmdBack, Label: "Back or close overlay", Description: "Dismiss active overlay or return to previous canvas", Group: "Navigation", Default: []string{"esc"}, Global: false},
	{ID: CmdNotifications, Label: "Notifications", Description: "Toggle notifications drawer", Group: "Navigation", Default: []string{"alt+n"}, Global: true, AllowInInput: true},

	// Conversations
	{ID: CmdSessions, Label: "Toggle sessions panel", Description: "Show or hide the sessions sidebar", Group: "Conversations", Default: []string{"ctrl+b"}, Global: true},
	{ID: CmdModels, Label: "Toggle models panel", Description: "Show or hide the models sidebar", Group: "Conversations", Default: []string{"alt+m"}, Global: true, AllowInInput: true},
	{ID: CmdNewChat, Label: "New conversation", Description: "Start a fresh conversation", Group: "Conversations", Default: []string{"ctrl+n"}, Global: true},
	{ID: CmdVoice, Label: "Toggle voice", Description: "Start or stop hands-free voice", Group: "Conversations", Default: []string{"alt+v"}, Global: true, AllowInInput: true},
	{ID: CmdDictate, Label: "Dictate message", Description: "Dictate speech into the composer", Group: "Conversations", Default: []string{"alt+d"}, Global: false},

	// General
	{ID: CmdTheme, Label: "Toggle theme", Description: "Switch between dark and light theme", Group: "General", Default: []string{"alt+t"}, Global: true, AllowInInput: true},
	{ID: CmdEmergencyStop, Label: "Emergency stop", Description: "Pause or resume all active work", Group: "General", Default: []string{"alt+."}, Global: true, AllowInInput: true},
	{ID: CmdShortcuts, Label: "Keyboard shortcuts", Description: "Show active keyboard shortcuts", Group: "General", Default: []string{"?"}, Global: false},
	{ID: CmdQuit, Label: "Quit icebath", Description: "Leave icebath cleanly", Group: "General", Default: []string{"ctrl+q"}, Global: true, AllowInInput: true},

	// Text editing (Matrix built-ins)
	{ID: component.ActionSelectAll, Label: "Select all", Description: "Select all text in the active input", Group: "Editing", Default: []string{"ctrl+a", "super+a"}},
	{ID: component.ActionCopy, Label: "Copy", Description: "Copy selected text to clipboard", Group: "Editing", Default: []string{"ctrl+c", "super+c", "ctrl+shift+c", "ctrl+insert"}},
	{ID: component.ActionCut, Label: "Cut", Description: "Cut selected text to clipboard", Group: "Editing", Default: []string{"ctrl+x", "super+x"}},
	{ID: component.ActionPaste, Label: "Paste", Description: "Paste text or image from clipboard", Group: "Editing", Default: []string{"ctrl+v", "super+v", "ctrl+shift+v", "shift+insert"}},
	{ID: component.ActionUndo, Label: "Undo", Description: "Undo last edit", Group: "Editing", Default: []string{"ctrl+z", "super+z"}},
	{ID: component.ActionRedo, Label: "Redo", Description: "Redo last undone edit", Group: "Editing", Default: []string{"ctrl+y", "ctrl+shift+z", "super+y", "super+shift+z"}},
	{ID: component.ActionDeleteWordBack, Label: "Delete word back", Description: "Delete the word before the cursor", Group: "Editing", Default: []string{"ctrl+w", "ctrl+backspace", "alt+backspace"}},
	{ID: component.ActionDeleteWordForward, Label: "Delete word forward", Description: "Delete the word after the cursor", Group: "Editing", Default: []string{"alt+d", "ctrl+delete", "alt+delete"}},
	{ID: component.ActionDeleteLineStart, Label: "Delete to line start", Description: "Clear from cursor to start of line", Group: "Editing", Default: []string{"ctrl+u", "super+backspace"}},
	{ID: component.ActionDeleteLineEnd, Label: "Delete to line end", Description: "Clear from cursor to end of line", Group: "Editing", Default: []string{"ctrl+k", "super+delete"}},

	// Transcript / Stream
	{ID: component.ActionStreamCopy, Label: "Copy selection", Description: "Copy selected transcript text", Group: "Transcript", Default: []string{"y", "ctrl+c", "super+c", "ctrl+shift+c", "ctrl+insert"}},
	{ID: component.ActionStreamSelectAll, Label: "Select all transcript", Description: "Select all text in the focused stream", Group: "Transcript", Default: []string{"ctrl+a", "super+a"}},
	{ID: component.ActionStreamFind, Label: "Find in stream", Description: "Search within the focused stream", Group: "Transcript", Default: []string{"/", "ctrl+f", "super+f"}},
}

// DefaultMap returns a fresh [component.KeyMap] merging Matrix's editor defaults with Icebath's shell defaults.
func DefaultMap() component.KeyMap {
	km := component.DefaultKeyMap()
	for _, spec := range Catalog {
		km[spec.ID] = slices.Clone(spec.Default)
	}
	return km
}

// SpecByID looks up the catalog entry for id.
func SpecByID(id string) (Spec, bool) {
	for _, spec := range Catalog {
		if spec.ID == id {
			return spec, true
		}
	}
	return Spec{}, false
}

// Current provides the active client-local [*Service] to descendant TUI components (such as Settings and Help).
var Current = state.NewContext[*Service](nil)

// Service owns client-local TUI keybinding overrides, publishes the resolved [component.KeyMap]
// on [Service.Store], and persists user customizations strictly on the client filesystem.
type Service struct {
	mu        sync.Mutex
	path      string
	defaults  component.KeyMap
	overrides component.KeyMap
	Store     *state.Store[component.KeyMap]
}

// New constructs a Keybinding Service backed by client-local JSON overrides at path (empty = memory-only).
func New(path string) *Service {
	defs := DefaultMap()
	overrides := make(component.KeyMap)
	if path != "" {
		if loaded, err := readOverrides(path); err == nil {
			overrides = loaded
		}
	}
	s := &Service{
		path:      path,
		defaults:  defs,
		overrides: overrides,
		Store:     state.NewStore(defs.With(overrides)),
	}
	return s
}

// DefaultFile returns the canonical client-local keybindings file path inside localDir.
func DefaultFile(localDir string) string {
	if strings.TrimSpace(localDir) == "" {
		return ""
	}
	return filepath.Join(localDir, "tui-keys.json")
}

// Map returns a snapshot of the currently active [component.KeyMap].
func (s *Service) Map() component.KeyMap {
	if s == nil {
		return DefaultMap()
	}
	return s.Store.Get()
}

// Keys returns the active key patterns bound to id.
func (s *Service) Keys(id string) []string {
	return slices.Clone(s.Map().Keys(id))
}

// Hint returns the formatted primary keybind string for id (e.g. "Ctrl+K", "Alt+.", "?"), or "" if unbound.
func (s *Service) Hint(id string) string {
	return Format(s.Map().First(id))
}

// CompactHint returns a compact keybind hint for narrow chrome (e.g. "^K" for "ctrl+k"), or "" if unbound.
func (s *Service) CompactHint(id string) string {
	return FormatCompact(s.Map().First(id))
}

// IsCustom reports whether id currently has a user override.
func (s *Service) IsCustom(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.overrides[id]
	return ok
}

// Overrides returns a copy of all active client-local overrides.
func (s *Service) Overrides() component.KeyMap {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(component.KeyMap, len(s.overrides))
	for k, v := range s.overrides {
		out[k] = slices.Clone(v)
	}
	return out
}

// Set binds id to the normalized key patterns (an empty slice explicitly unbinds id) and persists to disk.
func (s *Service) Set(id string, patterns []string) error {
	if s == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	norm := normalizePatterns(patterns)
	s.mu.Lock()
	if slices.Equal(norm, s.defaults[id]) {
		delete(s.overrides, id)
	} else {
		s.overrides[id] = norm
	}
	next := s.defaults.With(s.overrides)
	err := s.persistLocked()
	s.mu.Unlock()
	s.Store.Set(next)
	return err
}

// Reset restores id to its default binding and persists to disk.
func (s *Service) Reset(id string) error {
	if s == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	s.mu.Lock()
	delete(s.overrides, id)
	next := s.defaults.With(s.overrides)
	err := s.persistLocked()
	s.mu.Unlock()
	s.Store.Set(next)
	return err
}

// ResetAll clears all user overrides, restores defaults, and persists to disk.
func (s *Service) ResetAll() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	clear(s.overrides)
	next := s.defaults.With(s.overrides)
	err := s.persistLocked()
	s.mu.Unlock()
	s.Store.Set(next)
	return err
}

// Path returns the backing client-local overrides file path, or "" if in-memory.
func (s *Service) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *Service) persistLocked() error {
	if s.path == "" {
		return nil
	}
	if len(s.overrides) == 0 {
		if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.overrides, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func readOverrides(path string) (component.KeyMap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string][]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := make(component.KeyMap, len(raw))
	for k, v := range raw {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		out[k] = normalizePatterns(v)
	}
	return out, nil
}

func normalizePatterns(in []string) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Hint resolves and formats the primary shortcut bound to id from [component.KeyBindings] in context.
func Hint(c *state.Ctx, id string) string {
	km := component.UseKeyMap(c)
	return Format(km.First(id, defaultFallback(id)...))
}

// CompactHint resolves and formats a compact shortcut hint (e.g. "^K") for id from [component.KeyBindings].
func CompactHint(c *state.Ctx, id string) string {
	km := component.UseKeyMap(c)
	return FormatCompact(km.First(id, defaultFallback(id)...))
}

func defaultFallback(id string) []string {
	if spec, ok := SpecByID(id); ok {
		return spec.Default
	}
	return nil
}

// Format converts a canonical key pattern ("ctrl+k", "alt+.", "esc", "?") to consistent UI display form ("Ctrl+K", "Alt+.", "Esc", "?").
func Format(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return ""
	}
	parts := splitPattern(pattern)
	for i, part := range parts {
		switch strings.ToLower(part) {
		case "ctrl":
			parts[i] = "Ctrl"
		case "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		case "super":
			parts[i] = "Super"
		case "esc", "escape":
			parts[i] = "Esc"
		case "enter":
			parts[i] = "Enter"
		case "tab":
			parts[i] = "Tab"
		case "space":
			parts[i] = "Space"
		case "backspace":
			parts[i] = "Backspace"
		case "delete":
			parts[i] = "Del"
		case "insert":
			parts[i] = "Ins"
		default:
			if len(part) == 1 {
				parts[i] = strings.ToUpper(part)
			} else if len(part) > 1 {
				parts[i] = strings.ToUpper(part[:1]) + part[1:]
			}
		}
	}
	return strings.Join(parts, "+")
}

// FormatCompact renders a dense shortcut label for compact UI surfaces ("ctrl+k" -> "^K", "alt+n" -> "Alt+N").
func FormatCompact(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return ""
	}
	parts := splitPattern(pattern)
	if len(parts) == 2 && strings.EqualFold(parts[0], "ctrl") && len(parts[1]) == 1 {
		return "^" + strings.ToUpper(parts[1])
	}
	return Format(pattern)
}

func splitPattern(pattern string) []string {
	var parts []string
	for rest := pattern; rest != ""; {
		i := strings.IndexByte(rest[1:], '+')
		if i < 0 {
			parts = append(parts, rest)
			break
		}
		parts = append(parts, rest[:i+1])
		rest = rest[i+2:]
	}
	return parts
}
