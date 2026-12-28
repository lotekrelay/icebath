package chat

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLeading(t *testing.T) {
	folder := t.TempDir()
	plain, spaced := filepath.Join(folder, "a.txt"), filepath.Join(folder, "my file.txt")
	for _, path := range []string{plain, spaced} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		text  string
		paths []string
		rest  string
	}{
		{plain, []string{plain}, ""},
		{plain + " and more", []string{plain}, "and more"},
		{"'" + spaced + "' " + plain + " look", []string{spaced, plain}, "look"},
		{filepath.Join(folder, `my\ file.txt`), []string{spaced}, ""},
		{"file://" + plain, []string{plain}, ""},
		{folder + " here", []string{folder}, "here"},
		{"/no/such/file here", nil, "/no/such/file here"},
		{"/model something", nil, "/model something"},
		{"just words", nil, "just words"},
		{"'" + spaced, nil, "'" + spaced},
	} {
		paths, rest := leading(test.text)
		if len(paths) != len(test.paths) || rest != test.rest {
			t.Errorf("%q: got %v and %q, want %v and %q", test.text, paths, rest, test.paths, test.rest)
			continue
		}
		for i, path := range paths {
			if path.Path != test.paths[i] {
				t.Errorf("%q: path %d is %q, want %q", test.text, i, path.Path, test.paths[i])
			}
		}
	}
}
