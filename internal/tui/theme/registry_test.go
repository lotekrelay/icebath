package theme

import (
	"testing"

	"github.com/lotekrelay/matrix/style"
)

func TestIcebathDualVariantAndSystemSeed(t *testing.T) {
	reg := DefaultRegistry
	spec, ok := reg.Get(DefaultID)
	if !ok {
		t.Fatalf("expected default theme %q in DefaultRegistry", DefaultID)
	}
	if spec.Name != "Icebath" {
		t.Fatalf("expected Name=Icebath, got %q", spec.Name)
	}
	if !spec.HasBoth() {
		t.Fatalf("expected Icebath to support both dark and light variants")
	}
	variants := spec.Variants()
	if len(variants) != 3 || variants[0] != VariantDark || variants[1] != VariantLight || variants[2] != VariantSystem {
		t.Fatalf("expected [dark light system], got %v", variants)
	}

	base := style.Settings{Density: style.Comfortable, Render: style.TextMode}
	sysSeed := spec.SeedFor(VariantSystem, base)
	if sysSeed.Scheme != style.SchemeAuto {
		t.Fatalf("expected SchemeAuto for System variant, got %v", sysSeed.Scheme)
	}
	if sysSeed.Density != style.Comfortable || sysSeed.Render != style.TextMode {
		t.Fatalf("expected non-scheme Settings preserved, got %+v", sysSeed.Settings)
	}
	if sysSeed.Background != style.LightDark(Light.Background, Dark.Background) {
		t.Fatalf("expected LightDark background pair for System seed")
	}
	if sysSeed.Primary != style.LightDark(Light.Primary, Dark.Primary) {
		t.Fatalf("expected LightDark primary pair for System seed")
	}
}

func TestSingleVariantThemeLocksToOnlyVariant(t *testing.T) {
	darkOnly := ThemeSpec{
		ID:   "midnight",
		Name: "Midnight",
		Dark: &Dark,
	}
	lightOnly := ThemeSpec{
		ID:    "paper",
		Name:  "Paper",
		Light: &Light,
	}
	reg := NewRegistry(Icebath, darkOnly, lightOnly)

	if len(reg.List()) != 3 {
		t.Fatalf("expected 3 registered themes, got %d", len(reg.List()))
	}
	if darkOnly.HasBoth() {
		t.Fatalf("darkOnly must not report HasBoth")
	}
	if got := darkOnly.Variants(); len(got) != 1 || got[0] != VariantDark {
		t.Fatalf("darkOnly variants: expected [dark], got %v", got)
	}
	if got := darkOnly.NormalizeVariant(VariantSystem); got != VariantDark {
		t.Fatalf("darkOnly NormalizeVariant(system): expected dark, got %v", got)
	}
	if seed := darkOnly.SeedFor(VariantLight, style.Settings{}); seed.Scheme != style.Dark {
		t.Fatalf("darkOnly SeedFor(light): expected concrete Dark scheme, got %v", seed.Scheme)
	}

	if got := lightOnly.Variants(); len(got) != 1 || got[0] != VariantLight {
		t.Fatalf("lightOnly variants: expected [light], got %v", got)
	}
	if got := lightOnly.NormalizeVariant(VariantDark); got != VariantLight {
		t.Fatalf("lightOnly NormalizeVariant(dark): expected light, got %v", got)
	}
	if seed := lightOnly.SeedFor(VariantSystem, style.Settings{}); seed.Scheme != style.Light {
		t.Fatalf("lightOnly SeedFor(system): expected concrete Light scheme, got %v", seed.Scheme)
	}
}
