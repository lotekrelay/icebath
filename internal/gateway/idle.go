package gateway

import (
	"os"

	"github.com/lotekrelay/icebath/v2/internal/config"
	gatewayconfig "github.com/lotekrelay/icebath/v2/internal/gateway/config"
)

// Idle invokes each with the title of every disabled platform in cfg that the user set up: it holds every credential it connects
// with, and either a setting in its section besides the switch was written or it has saved state in its platform folder (such as a
// QR-linked account).
func (g *Gateway) Idle(cfg *config.Config, each func(title string)) {
	for _, platform := range g.Platforms(cfg) {
		missing, _ := Missing(cfg, platform)
		if !cfg.GetBool(gatewayconfig.Enabled(platform.Name)) && missing == "" && (written(cfg, platform) || stored(cfg, platform)) {
			each(platform.Title)
		}
	}
}

// stored reports whether platform tracks its own linked state (Lacks) and has saved files in its profile platform folder.
func stored(cfg *config.Config, platform Platform) bool {
	if platform.Lacks == nil {
		return false
	}
	entries, err := os.ReadDir(Folder(cfg, platform.Name))
	return err == nil && len(entries) > 0
}

// written reports whether the user set a setting in platform's settings section besides turning it on or off.
func written(cfg *config.Config, platform Platform) bool {
	section, ok := cfg.Section(gatewayconfig.Platform(platform.Name))
	if !ok {
		return false
	}
	for _, setting := range section.Settings {
		if setting.Key != gatewayconfig.Enabled(platform.Name) && cfg.Configured(setting.Key) {
			return true
		}
	}
	return false
}
