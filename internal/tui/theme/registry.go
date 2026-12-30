package theme

import (
	"cmp"
	"slices"

	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// DefaultID is the built-in default icebath theme identifier.
const DefaultID = "icebath"

// Variant identifies the user's selected color-polarity variant for a theme.
type Variant string

const (
	VariantDark   Variant = "dark"
	VariantLight  Variant = "light"
	VariantSystem Variant = "system"
)

// Label returns the human-readable title for a theme variant.
func (v Variant) Label() string {
	switch v {
	case VariantLight:
		return "Light"
	case VariantSystem:
		return "System"
	default:
		return "Dark"
	}
}

// PaletteHooks allows future custom themes to override brand accents and hero/wave gradients.
type PaletteHooks struct {
	Crimson       func(style.Theme) style.Color
	BrandGradient func(style.Theme) []style.Color
}

// ThemeSpec describes one named UI theme (extensible for future custom themes, layout presets, and art packs).
type ThemeSpec struct {
	ID          string
	Name        string
	Description string
	Author      string
	Dark        *style.Seed       // nil if this theme has no dark variant
	Light       *style.Seed       // nil if this theme has no light variant
	Density     style.Density     // optional theme default density (0 = inherit)
	Palette     PaletteHooks      // optional brand/art color overrides
	Meta        map[string]string // forward-compatible extension metadata
}

// HasDark reports whether this theme provides a dark variant.
func (s ThemeSpec) HasDark() bool { return s.Dark != nil }

// HasLight reports whether this theme provides a light variant.
func (s ThemeSpec) HasLight() bool { return s.Light != nil }

// HasBoth reports whether this theme provides both dark and light variants (enabling System auto-switching).
func (s ThemeSpec) HasBoth() bool { return s.Dark != nil && s.Light != nil }

// Variants returns the dynamically supported variants for this theme.
// Dual-variant themes expose Dark, Light, and System; single-variant themes expose only their single variant.
func (s ThemeSpec) Variants() []Variant {
	switch {
	case s.HasBoth():
		return []Variant{VariantDark, VariantLight, VariantSystem}
	case s.HasLight():
		return []Variant{VariantLight}
	default:
		return []Variant{VariantDark}
	}
}

// NormalizeVariant clamps v to a variant supported by this theme.
func (s ThemeSpec) NormalizeVariant(v Variant) Variant {
	allowed := s.Variants()
	if slices.Contains(allowed, v) {
		return v
	}
	return allowed[0]
}

// SeedFor constructs the Matrix style.Seed for variant v while preserving non-scheme style.Settings.
// When v is VariantSystem on a dual-variant theme, Matrix style.LightDark + style.SchemeAuto
// resolves the exact handcrafted Light or Dark palette and live-switches with OS/terminal polarity.
func (s ThemeSpec) SeedFor(v Variant, base style.Settings) style.Seed {
	v = s.NormalizeVariant(v)
	outSettings := base
	if s.Density != 0 && outSettings.Density == 0 {
		outSettings.Density = s.Density
	}

	switch {
	case v == VariantSystem && s.HasBoth():
		outSettings.Scheme = style.SchemeAuto
		return style.Seed{
			Settings:   outSettings,
			Background: style.LightDark(s.Light.Background, s.Dark.Background),
			Text:       style.LightDark(s.Light.Text, s.Dark.Text),
			Primary:    style.LightDark(s.Light.Primary, s.Dark.Primary),
			Secondary:  style.LightDark(s.Light.Secondary, s.Dark.Secondary),
		}
	case v == VariantLight && s.HasLight():
		out := *s.Light
		outSettings.Scheme = style.Light
		out.Settings = outSettings
		return out
	case s.HasDark():
		out := *s.Dark
		outSettings.Scheme = style.Dark
		out.Settings = outSettings
		return out
	case s.HasLight():
		out := *s.Light
		outSettings.Scheme = style.Light
		out.Settings = outSettings
		return out
	default:
		out := Dark
		outSettings.Scheme = style.Dark
		out.Settings = outSettings
		return out
	}
}

// Icebath is the flagship built-in glacial theme with handcrafted Dark and Light variants.
var Icebath = ThemeSpec{
	ID:          DefaultID,
	Name:        "Icebath",
	Description: "Glacial slate and frost-blue default theme.",
	Dark:        &Dark,
	Light:       &Light,
}

// Registry holds all installed UI themes in deterministic display order.
type Registry struct {
	order []string
	byID  map[string]ThemeSpec
}

// NewRegistry constructs a theme registry populated with specs.
func NewRegistry(specs ...ThemeSpec) *Registry {
	r := &Registry{byID: make(map[string]ThemeSpec, len(specs))}
	for _, s := range specs {
		r.Register(s)
	}
	return r
}

// Register adds or replaces a theme in the registry.
func (r *Registry) Register(spec ThemeSpec) {
	if spec.ID == "" {
		return
	}
	if _, exists := r.byID[spec.ID]; !exists {
		r.order = append(r.order, spec.ID)
	}
	r.byID[spec.ID] = spec
}

// List returns all registered themes in display order.
func (r *Registry) List() []ThemeSpec {
	if r == nil {
		return nil
	}
	out := make([]ThemeSpec, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id])
	}
	return out
}

// Get looks up a theme by ID.
func (r *Registry) Get(id string) (ThemeSpec, bool) {
	if r == nil {
		return ThemeSpec{}, false
	}
	spec, ok := r.byID[id]
	return spec, ok
}

// Default returns the built-in Icebath theme (or the first registered theme).
func (r *Registry) Default() ThemeSpec {
	if spec, ok := r.Get(DefaultID); ok {
		return spec
	}
	if r != nil && len(r.order) > 0 {
		return r.byID[r.order[0]]
	}
	return Icebath
}

// DefaultRegistry is the production theme registry populated with Icebath.
var DefaultRegistry = NewRegistry(Icebath)

// Selection records the active theme ID and chosen variant.
type Selection struct {
	ThemeID string
	Variant Variant
}

// SelectionFromSeed derives a Selection from an initial Matrix style.Seed.
func SelectionFromSeed(seed style.Seed) Selection {
	v := VariantDark
	switch seed.Scheme {
	case style.Light:
		v = VariantLight
	case style.SchemeAuto:
		v = VariantSystem
	}
	return Selection{ThemeID: DefaultID, Variant: v}
}

// Controller is provided via reactive context from app.go so Settings and global commands
// share a single authoritative theme registry and selection state.
type Controller struct {
	Registry  *Registry
	Selection Selection
	Apply     func(themeID string, variant Variant)
}

// Active returns the currently active ThemeSpec and normalized Variant.
func (ctl Controller) Active() (ThemeSpec, Variant) {
	reg := ctl.Registry
	if reg == nil {
		reg = DefaultRegistry
	}
	spec, ok := reg.Get(cmp.Or(ctl.Selection.ThemeID, DefaultID))
	if !ok {
		spec = reg.Default()
	}
	return spec, spec.NormalizeVariant(ctl.Selection.Variant)
}

// Control provides the active theme registry and setter down the component tree.
var Control = state.NewContext(Controller{
	Registry:  DefaultRegistry,
	Selection: Selection{ThemeID: DefaultID, Variant: VariantDark},
})
