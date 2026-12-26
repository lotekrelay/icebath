package pet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallFromReadsWhatTheTextNames checks the request built for a URL, a file on this computer by its full path and by a path
// relative to a folder, a bare name, and the refusals of an empty text, a folder, a missing path and a file past the limit.
func TestInstallFromReadsWhatTheTextNames(t *testing.T) {
	dir := t.TempDir()
	if request, err := InstallFrom("  HTTPS://pets.example/fox.zip ", ""); err != nil || request.GetAddress() != "HTTPS://pets.example/fox.zip" {
		t.Errorf("InstallFrom(URL) = %v, %v, want the address", request, err)
	}
	file := filepath.Join(dir, "fox.webp")
	if err := os.WriteFile(file, []byte("sheet"), 0o600); err != nil {
		t.Fatal(err)
	}
	if request, err := InstallFrom(file, ""); err != nil || string(request.GetData()) != "sheet" || request.GetFile() != "fox.webp" {
		t.Errorf("InstallFrom(file) = %v, %v, want its bytes and name", request, err)
	}
	if request, err := InstallFrom("fox.webp", dir); err != nil || string(request.GetData()) != "sheet" {
		t.Errorf("InstallFrom(relative file) = %v, %v, want its bytes read from the folder", request, err)
	}
	if request, err := InstallFrom("sleepy-fox", dir); err != nil || request.GetEntry() != "sleepy-fox" {
		t.Errorf("InstallFrom(name) = %v, %v, want the index entry", request, err)
	}
	big := filepath.Join(dir, "big.zip")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(FileMost + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, text := range []string{"", "  ", dir, filepath.Join(dir, "missing.zip"), big} {
		if request, err := InstallFrom(text, ""); err == nil {
			t.Errorf("InstallFrom(%q) = %v, want it refused", text, request)
		} else if !strings.HasSuffix(err.Error(), ".") {
			t.Errorf("InstallFrom(%q) error %q is not a sentence", text, err)
		}
	}
}

// TestTheCatalogListsEachPetOnce checks that the catalog lists a pet submitted again under another name once, by its curated entry,
// while pets with the same title from another author or from no named author stay, and ParseIndex keeps every entry installable.
func TestTheCatalogListsEachPetOnce(t *testing.T) {
	entries, err := ParseIndex([]byte(`{"pets": [
		{"slug": "eddy", "displayName": "Eddy", "kind": "creature", "submittedBy": "Alex S.", "spritesheetUrl": "https://pets.example/eddy/s.webp"},
		{"slug": "eddy-2", "displayName": "Eddy", "kind": "creature", "submittedBy": "alex s.",
			"spritesheetUrl": "https://pets.example/curated/eddy-2/s.webp"},
		{"slug": "eddy-3", "displayName": "Eddy", "kind": "creature", "submittedBy": "Sam", "spritesheetUrl": "https://pets.example/eddy-3/s.webp"},
		{"slug": "cat", "displayName": "Cat", "spritesheetUrl": "https://pets.example/cat/s.webp"},
		{"slug": "cat-2", "displayName": "Cat", "spritesheetUrl": "https://pets.example/cat-2/s.webp"}]}`))
	if err != nil || len(entries) != 5 {
		t.Fatalf("ParseIndex = %d entries, %v, want all 5", len(entries), err)
	}
	var names []string
	for _, e := range Listed(entries) {
		names = append(names, e.Name)
	}
	if got := strings.Join(names, " "); got != "eddy-2 eddy-3 cat cat-2" {
		t.Errorf("Listed = %s, want eddy-2 eddy-3 cat cat-2", got)
	}
}
