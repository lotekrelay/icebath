// Package web is icebath-web, the complete browser client. It holds no logic of its own: it is the client's files, which the icebath program
// hands to the server (ServerOptions.Webapp and MainOptions.Webapp of its Go package), and the server serves them under /webapp/ on its own listener.
//
// The client is in app: standard JavaScript modules, CSS and fonts that a browser loads as they are. README.md says how it is built.
package web

import (
	"bytes"
	"embed"
	"fmt"
	"html"
	"io/fs"
	"runtime/debug"
	"time"
)

//go:generate go run -tags goolm ./internal/gen

// The declaration files in js/gen are for editors and checkers, so they stay out.
//
//go:embed app/index.html app/css app/fonts app/img app/js/*.js app/js/core app/js/link app/js/gen/*.js app/js/ui app/js/shell app/js/settingsform app/js/voice app/js/automations app/js/chat app/js/messaging app/js/models app/js/safety app/js/settings app/js/system app/js/tasks app/js/toolbox
var bundle embed.FS

// Files returns the client's files with index.html at the root. The page names the version of the program they are compiled into, which the
// client tells the server.
func Files() (fs.FS, error) {
	files, err := fs.Sub(bundle, "app")
	if err != nil {
		return nil, err
	}
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, err
	}
	const mark = `<meta name="icebath-version" content="">`
	if !bytes.Contains(page, []byte(mark)) {
		return nil, fmt.Errorf("index.html has no place for the version")
	}
	page = bytes.Replace(page, []byte(mark), fmt.Appendf(nil, `<meta name="icebath-version" content="%s">`, html.EscapeString(version())), 1)
	return named{files, page}, nil
}

// version returns the release this program was built from, empty for a development build.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "(devel)" {
		return ""
	}
	return info.Main.Version
}

// named is the client's files with the version in its page.
type named struct {
	fs.FS
	page []byte
}

func (n named) Open(name string) (fs.File, error) {
	if name == "index.html" {
		return &page{Reader: bytes.NewReader(n.page), size: int64(len(n.page))}, nil
	}
	return n.FS.Open(name)
}

// page is index.html as an open file.
type page struct {
	*bytes.Reader
	size int64
}

func (p *page) Stat() (fs.FileInfo, error) { return p, nil }
func (p *page) Close() error               { return nil }
func (p *page) Name() string               { return "index.html" }
func (p *page) Size() int64                { return p.size }
func (p *page) Mode() fs.FileMode          { return 0o444 }
func (p *page) ModTime() time.Time         { return time.Time{} }
func (p *page) IsDir() bool                { return false }
func (p *page) Sys() any                   { return nil }
