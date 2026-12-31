package harness_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
)

func TestMain(m *testing.M) { harness.Main(m) }

// TestRequestsStayHere asks for a page of the network. The request ends at the proxy that is not there.
func TestRequestsStayHere(t *testing.T) {
	harness.Home(t)
	answer, err := http.Get("https://example.com/")
	if err == nil {
		answer.Body.Close()
		t.Error("A request left this computer.")
	} else if !strings.Contains(err.Error(), "127.0.0.1:1") {
		t.Errorf("The request failed for another reason than the missing proxy: %v", err)
	}
}

// TestWorksInAScratchFolder leaves the source tree, and keeps the folder a test chose.
func TestWorksInAScratchFolder(t *testing.T) {
	source := folder(t)
	t.Run("of the harness", func(t *testing.T) {
		harness.Home(t)
		if at := folder(t); strings.HasPrefix(at, source) || !strings.HasPrefix(at, filepath.Dir(os.Getenv("HOME"))) {
			t.Errorf("The test works in %s.", at)
		}
	})
	t.Run("of the test", func(t *testing.T) {
		own := t.TempDir()
		t.Chdir(own)
		harness.Home(t)
		if at := folder(t); at != own {
			t.Errorf("The test works in %s and chose %s.", at, own)
		}
	})
	if at := folder(t); at != source {
		t.Errorf("The tests after it work in %s.", at)
	}
}

func folder(t *testing.T) string {
	t.Helper()
	at, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return at
}
