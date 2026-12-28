package tui

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// source is one of the client's Go files, excluding tests: its text, and its name for each package it imports.
type source struct {
	path    string
	text    string
	imports map[string]string // The file's package names by import path
}

// sources reads the client's Go files.
func sources(t *testing.T) []source {
	t.Helper()
	var all []source
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if strings.Contains(path, "kittest") || strings.Contains(path, "protodoc") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, raw, parser.ImportsOnly)
		if err != nil {
			return err
		}
		s := source{path: path, text: string(raw), imports: map[string]string{}}
		for _, spec := range file.Imports {
			at, _ := strconv.Unquote(spec.Path.Value)
			name := at[strings.LastIndex(at, "/")+1:]
			if spec.Name != nil {
				name = spec.Name.Name
			} else if strings.HasPrefix(name, "v") && len(name) <= 3 {
				// The generated packages are named after their folder and version, for example cronv1.
				parts := strings.Split(at, "/")
				name = parts[len(parts)-2] + name
			}
			s.imports[at] = name
		}
		all = append(all, s)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// TestEveryCallIsReached checks that the client uses every server call. It either refers to the call's request type where it makes
// the call, or uses the client library helper listed in reach.
func TestEveryCallIsReached(t *testing.T) {
	all := sources(t)
	whole := strings.Builder{}
	for _, s := range all {
		whole.WriteString(s.text)
	}
	text := whole.String()
	var missing []string
	total := 0
	for _, service := range kit.Services() {
		for i := range service.Methods().Len() {
			method := service.Methods().Get(i)
			total++
			name := string(service.Name()) + "." + string(method.Name())
			if by, ok := reach[name]; ok {
				if by.helper != "" && !regexp.MustCompile(`\b`+regexp.QuoteMeta(by.helper)+`\b`).MatchString(text) {
					missing = append(missing, name+" (through "+by.helper+", which is not used)")
				}
				continue
			}
			if !named(all, service, method) {
				missing = append(missing, name)
			}
		}
	}
	sort.Strings(missing)
	t.Logf("the client uses %d of %d server calls", total-len(missing), total)
	if len(missing) > 0 {
		t.Errorf("the client does not use %d server calls:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
	for name := range reach {
		service, method, _ := strings.Cut(name, ".")
		if !known(service, method) {
			t.Errorf("reach lists %s, which the server does not have", name)
		}
	}
}

// named reports whether a client file makes a call, either by calling the method on the service's client or by building the call's
// request.
func named(all []source, service protoreflect.ServiceDescriptor, method protoreflect.MethodDescriptor) bool {
	message, err := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName())
	if err != nil {
		return false
	}
	gotype := reflect.TypeOf(message.Zero().Interface()).Elem()
	request := gotype.Name()
	// A request type from another package, such as an empty message, does not identify the call.
	foreign := !strings.HasPrefix(string(method.Input().FullName()), string(service.ParentFile().Package())+".")
	maker := "New" + string(service.Name()) + "Client"
	call := regexp.MustCompile(`\.` + string(method.Name()) + `\(`)
	for _, s := range all {
		if alias, ok := s.imports[gotype.PkgPath()]; ok && !foreign {
			if regexp.MustCompile(`\b` + alias + `\.` + request + `\b`).MatchString(s.text) {
				return true
			}
		}
		if strings.Contains(s.text, maker+"(") && call.MatchString(s.text) {
			return true
		}
	}
	return false
}

// known reports whether the server has a call.
func known(service, method string) bool {
	for _, sd := range kit.Services() {
		if string(sd.Name()) == service && sd.Methods().ByName(protoreflect.Name(method)) != nil {
			return true
		}
	}
	return false
}
