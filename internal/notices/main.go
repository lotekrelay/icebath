// Command notices writes THIRD_PARTY_NOTICES, the file every release of the icebath program carries. It takes what the server module
// says about itself (the Go standard library and the code copied into the server's source tree) and adds a section for every Go module
// linked into the program on any release target, at the version go.mod requires. Run it from anywhere in the repository after go.mod
// changes: it takes no arguments.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	// The notices file has this name in this repository and in the server module
	fileName = "THIRD_PARTY_NOTICES"
	// The server module. Its notices file is where this one starts
	serverModule = "github.com/lotekrelay/icebath-server/v2"
	// The program's package, which the notices are for
	program = "./cmd/icebath"
	// Build tag every release build sets
	releaseTag = "goolm"
	// How a module section's title starts. The module path and its version follow
	moduleTitle = "Module: "
)

// Lines that separate the sections of the file and the files in a section.
var (
	sectionLine = strings.Repeat("=", 100)
	fileLine    = strings.Repeat("-", 100)
)

// noticeFile matches the name of a license or notice file at the top of a module.
var noticeFile = regexp.MustCompile(`^(LICEN[SC]E|COPYING|NOTICE|PATENTS)`)

// target is one platform a release is built for.
type target struct {
	os, arch, cgo string
}

// targets are the platforms .goreleaser.yaml builds: the desktop and server platforms without cgo, and Android with it.
var targets = []target{
	{"linux", "amd64", "0"}, {"linux", "arm64", "0"}, {"darwin", "amd64", "0"}, {"darwin", "arm64", "0"},
	{"windows", "amd64", "0"}, {"windows", "arm64", "0"},
	{"android", "arm64", "1"}, {"android", "arm", "1"}, {"android", "amd64", "1"}, {"android", "386", "1"},
}

// module is one build list entry as go list -m -json prints it.
type module struct {
	Path, Version, Dir string
	Main               bool
}

func main() {
	root, text, err := generate()
	if err == nil {
		err = os.WriteFile(filepath.Join(root, fileName), []byte(text), 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices: "+err.Error())
		os.Exit(1)
	}
}

// goTool runs the go command in dir with env added and returns what it printed. It leaves a go.work beside the checkout out, because a
// release is built from the versions go.mod requires.
func goTool(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GOWORK=off"), env...)
	var failed bytes.Buffer
	cmd.Stderr = &failed
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(failed.String()))
	}
	return out, nil
}

// generate returns the root of this repository and the text THIRD_PARTY_NOTICES has for the versions go.mod requires.
func generate() (string, string, error) {
	out, err := goTool("", nil, "list", "-m", "-json", "all")
	if err != nil {
		return "", "", err
	}
	root, listed := "", map[string]module{}
	for decoder := json.NewDecoder(bytes.NewReader(out)); ; {
		var m module
		if err := decoder.Decode(&m); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", "", fmt.Errorf("go list -m -json all: %v", err)
		}
		if m.Main {
			root = m.Dir
			continue
		}
		listed[m.Path] = m
	}
	if root == "" {
		return "", "", errors.New("go list reports nothing as the main module. Run this inside the repository.")
	}
	linked, err := linkedModules(root)
	if err != nil {
		return "", "", err
	}
	server, ok := listed[serverModule]
	if !ok || server.Dir == "" {
		return "", "", fmt.Errorf("%s is not downloaded. Run go mod download.", serverModule)
	}
	theirs, err := os.ReadFile(filepath.Join(server.Dir, fileName))
	if err != nil {
		return "", "", err
	}
	sections := strings.Split(string(theirs), "\n"+sectionLine+"\n")
	// The server's file is kept up to its first module section: its opening text, the Go standard library and the copied code.
	kept, said := sections[:1], map[string]string{}
	for _, section := range sections[1:] {
		title, _, _ := strings.Cut(section, "\n")
		if rest, isModule := strings.CutPrefix(title, moduleTitle); isModule {
			said[rest] = strings.TrimRight(section, "\n") + "\n"
			continue
		}
		kept = append(kept, strings.TrimRight(section, "\n")+"\n")
	}
	// Sections are ordered like the server's file: by module path without regard to letter case.
	paths := slices.SortedFunc(maps.Keys(linked), func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
	})
	for _, path := range paths {
		m, ok := listed[path]
		if !ok || m.Dir == "" || m.Version == "" {
			return "", "", fmt.Errorf("%s is linked into the program but not downloaded at a version. Run go mod download.", path)
		}
		section, err := sectionOf(m)
		if err != nil {
			return "", "", err
		}
		// The server's file says the same about a module both builds have at one version. A difference means the two repositories no
		// longer pick a module's files by the same rule.
		if their, both := said[m.Path+" "+m.Version]; both && their != section {
			return "", "", fmt.Errorf("the section for %s %s differs from what %s has in %s", m.Path, m.Version, serverModule, fileName)
		}
		kept = append(kept, section)
	}
	return root, strings.Join(kept, "\n"+sectionLine+"\n"), nil
}

// linkedModules returns the path for every module, other than this one, that has a package in the program on any release target.
func linkedModules(root string) (map[string]bool, error) {
	var mu sync.Mutex
	var group sync.WaitGroup
	linked, failed := map[string]bool{}, []error(nil)
	for _, t := range targets {
		group.Go(func() {
			out, err := goTool(root, []string{"GOOS=" + t.os, "GOARCH=" + t.arch, "CGO_ENABLED=" + t.cgo},
				"list", "-deps", "-tags", releaseTag, "-f", "{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}", program)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = append(failed, fmt.Errorf("%s/%s: %w", t.os, t.arch, err))
				return
			}
			for path := range strings.FieldsSeq(string(out)) {
				linked[path] = true
			}
		})
	}
	group.Wait()
	if err := errors.Join(failed...); err != nil {
		return nil, err
	}
	if len(linked) == 0 {
		return nil, fmt.Errorf("%s links nothing from another module", program)
	}
	return linked, nil
}

// sectionOf returns the section of the module m: its title, then each license and notice file at the top of the module word for word.
func sectionOf(m module) (string, error) {
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(moduleTitle + m.Path + " " + m.Version + "\n")
	files := 0
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !noticeFile.MatchString(entry.Name()) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(m.Dir, entry.Name()))
		if err != nil {
			return "", err
		}
		b.WriteString(fileLine + "\nFile: " + entry.Name() + "\n\n" + strings.TrimRight(string(text), "\n") + "\n")
		files++
	}
	if files == 0 {
		return "", fmt.Errorf("%s %s has no license or notice file at its top", m.Path, m.Version)
	}
	return b.String(), nil
}
