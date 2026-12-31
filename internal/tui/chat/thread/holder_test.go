package thread

import (
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
)

// TestOther names the one other window of a conversation, and nobody when it is not certain which it is.
func TestOther(t *testing.T) {
	for want, kinds := range map[string][]string{"webapp": {icebath.KindTUI, "webapp"}, icebath.KindTUI: {icebath.KindTUI, icebath.KindTUI}, "": {icebath.KindTUI, "webapp", "desktop"}, "desktop": {"desktop"}} {
		var all []*serverv1.Viewer
		for _, kind := range kinds {
			all = append(all, &serverv1.Viewer{Kind: kind})
		}
		if got := other(all); got != want {
			t.Errorf("Beside this window %v shows it, and it is %q and not %q.", kinds, got, want)
		}
	}
	if got := other([]*serverv1.Viewer{{Kind: icebath.KindTUI}}); got != "" {
		t.Errorf("This window alone counts as another one: %q", got)
	}
}
