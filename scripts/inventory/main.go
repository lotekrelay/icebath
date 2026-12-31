// Command featuremap measures what the server has and what each layer above it reaches: the services the server mounts, the functions of
// its SDK, the terminal client and the web client. It writes docs/FEATURE_MAP.md and docs/feature-map-methods.csv.
//
// Run it from the root of the repository, with the server beside it as go.work says:
//
//	go run -tags goolm ./internal/featuremap
//
// It reads source and runs nothing of the server or the clients. "Reaches" means that code names the method of the server, directly or
// through a function of the SDK. It does not say that the control is right.
package main

import (
	"bufio"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	srv = "github.com/lotekrelay/icebath-server/v2"
	cli = "github.com/lotekrelay/icebath/v3"
	// The two clients, as the keys of what each reaches.
	terminal = "terminal"
	web      = "web"
)

// listed is what the go command says of a package.
type listed struct {
	ImportPath, Dir, Export, Doc string
	GoFiles, CgoFiles, Imports   []string
}

// checked is a package read from source with its types.
type checked struct {
	path  string
	files []*ast.File
	info  *types.Info
}

// handled is one method of a service as the server mounts it.
type handled struct {
	at    string
	lines int
	// conditional is set when the body can answer that the method is not implemented.
	conditional bool
}

// unit is a package of the server, or a plugin, with the ways into it.
type unit struct {
	path, doc           string
	lines               int
	own, through, users []string
	tools, slash, http  int
}

type scan struct {
	fset     *token.FileSet
	pkgs     map[string]*listed
	server   string                       // The folder of the server.
	services map[string][]string          // Every service with its methods.
	kinds    map[string]string            // Whether a method streams, by its full name.
	clients  map[string]string            // The service of each generated client interface, by package path and name.
	handlers map[string]string            // The same for each generated handler interface.
	mounted  map[string]handled           // Where the server has each method.
	mounts   map[string][]string          // The services each package of the server mounts.
	direct   map[string]map[string]string // The methods each function names, with where.
	edges    map[string]map[string]bool   // The functions of the SDK and the clients each function names.
	sdk      map[string][]string          // The methods each exported function of the SDK reaches.
	sdkUsed  map[string]bool              // The exported functions of the SDK a client names.
	reached  map[string]map[string]string // By client: the methods it reaches, with where.
	failed   int                          // Type errors met while reading, which a package the go command builds does not have.
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "featuremap:", err)
		os.Exit(1)
	}
}

func run() error {
	s := &scan{fset: token.NewFileSet(), pkgs: map[string]*listed{}, services: map[string][]string{}, kinds: map[string]string{},
		clients: map[string]string{}, handlers: map[string]string{}, mounted: map[string]handled{}, mounts: map[string][]string{},
		direct: map[string]map[string]string{}, edges: map[string]map[string]bool{}, sdk: map[string][]string{}, sdkUsed: map[string]bool{},
		reached: map[string]map[string]string{terminal: {}, web: {}}}
	if err := s.list(); err != nil {
		return err
	}
	if err := s.protos(); err != nil {
		return err
	}
	imports := importer.ForCompiler(s.fset, "gc", func(path string) (io.ReadCloser, error) {
		if p := s.pkgs[path]; p != nil && p.Export != "" {
			return os.Open(p.Export)
		}
		return nil, fmt.Errorf("the go command built no %s", path)
	})
	if err := s.catalog(imports); err != nil {
		return err
	}
	var read []*checked
	for _, path := range slices.Sorted(maps.Keys(s.pkgs)) {
		p := s.pkgs[path]
		switch {
		case path == srv, strings.HasPrefix(path, srv+"/internal/") && mountsSomething(p):
		case strings.HasPrefix(path, cli+"/") && !strings.HasSuffix(path, "/internal/featuremap"):
		default:
			continue
		}
		if c := s.check(imports, p); c != nil {
			read = append(read, c)
		}
	}
	for _, c := range read {
		s.calls(c)
	}
	for _, c := range read {
		s.mountsOf(c)
	}
	s.closeOver(read)
	if err := s.webCalls(); err != nil {
		return err
	}
	return s.write()
}

// list asks the go command for every package of the server and the clients, with the files it built them from.
func (s *scan) list() error {
	cmd := exec.Command("go", "list", "-export", "-deps", "-tags", "goolm", "-json=ImportPath,Dir,Export,Doc,GoFiles,CgoFiles,Imports", "./...", srv+"/...")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	for d := json.NewDecoder(out); ; {
		p := &listed{}
		if err := d.Decode(p); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		s.pkgs[p.ImportPath] = p
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("go list: %w", err)
	}
	if s.pkgs[srv] == nil || s.pkgs[cli+"/cmd/icebath"] == nil {
		return fmt.Errorf("run it from the root of the client, with the server in go.work")
	}
	s.server = s.pkgs[srv].Dir
	return nil
}

var (
	protoPackage = regexp.MustCompile(`(?m)^package\s+([\w.]+);`)
	protoService = regexp.MustCompile(`(?ms)^service\s+(\w+)\s*\{(.*?)^\}`)
	protoMethod  = regexp.MustCompile(`rpc\s+(\w+)\s*\(\s*(stream\s+)?[\w.]+\s*\)\s*returns\s*\(\s*(stream\s+)?[\w.]+\s*\)`)
)

// protos reads how each method streams from the server's proto files.
func (s *scan) protos() error {
	return filepath.WalkDir(filepath.Join(s.server, "proto"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".proto") {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		in := protoPackage.FindSubmatch(text)
		for _, service := range protoService.FindAllSubmatch(text, -1) {
			for _, m := range protoMethod.FindAllSubmatch(service[2], -1) {
				kind := "unary"
				switch {
				case len(m[2]) > 0 && len(m[3]) > 0:
					kind = "both stream"
				case len(m[2]) > 0:
					kind = "client streams"
				case len(m[3]) > 0:
					kind = "server streams"
				}
				s.kinds[string(in[1])+"."+string(service[1])+"/"+string(m[1])] = kind
			}
		}
		return nil
	})
}

// catalog reads every service and its methods from the generated packages.
func (s *scan) catalog(imports types.Importer) error {
	for path := range s.pkgs {
		if !strings.HasPrefix(path, srv+"/pkg/gen/") || !strings.HasSuffix(path, "connect") {
			continue
		}
		p, err := imports.Import(path)
		if err != nil {
			return err
		}
		for _, name := range p.Scope().Names() {
			named, ok := p.Scope().Lookup(name).(*types.Const)
			base, isName := strings.CutSuffix(name, "Name")
			if !ok || !isName {
				continue
			}
			client, ok := p.Scope().Lookup(base + "Client").(*types.TypeName)
			if !ok {
				continue
			}
			of, ok := client.Type().Underlying().(*types.Interface)
			if !ok {
				continue
			}
			full := strings.Trim(named.Val().ExactString(), `"`)
			s.clients[path+"."+base+"Client"], s.handlers[path+"."+base+"Handler"] = full, full
			for m := range of.Methods() {
				s.services[full] = append(s.services[full], m.Name())
			}
			slices.Sort(s.services[full])
		}
	}
	if len(s.services) == 0 {
		return fmt.Errorf("the server has no generated services")
	}
	return nil
}

var registers = regexp.MustCompile(`\bRegister\w+Handler\(`)

// mountsSomething reports whether a package of the server calls a generated function that mounts a service.
func mountsSomething(p *listed) bool {
	for _, name := range p.GoFiles {
		if text, err := os.ReadFile(filepath.Join(p.Dir, name)); err == nil && registers.Match(text) {
			return true
		}
	}
	return false
}

// check reads a package from source. Everything it imports comes from what the go command built.
func (s *scan) check(imports types.Importer, p *listed) *checked {
	if len(p.GoFiles) == 0 || len(p.CgoFiles) > 0 {
		return nil
	}
	c := &checked{path: p.ImportPath, info: &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Types: map[ast.Expr]types.TypeAndValue{}}}
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(s.fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			s.failed++
			continue
		}
		c.files = append(c.files, f)
	}
	conf := types.Config{Importer: imports, Error: func(error) { s.failed++ }}
	conf.Check(p.ImportPath, s.fset, c.files, c.info)
	return c
}

func (s *scan) where(at token.Pos) string {
	p := s.fset.Position(at)
	file := p.Filename
	for _, root := range []string{s.server, s.pkgs[cli+"/cmd/icebath"].Dir + "/../.."} {
		if inside, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(inside, "..") {
			file = inside
			break
		}
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(file), p.Line)
}

// named returns the named type of a type, through a pointer and an alias.
func named(t types.Type) *types.Named {
	if t == nil {
		return nil
	}
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, _ := types.Unalias(t).(*types.Named)
	return n
}

// nameOf returns the package path and name of a named type, empty for any other.
func nameOf(t types.Type) string {
	n := named(t)
	if n == nil || n.Obj().Pkg() == nil {
		return ""
	}
	return n.Obj().Pkg().Path() + "." + n.Obj().Name()
}

// key names a function the same way wherever it was read from.
func key(fn *types.Func) string {
	fn = fn.Origin()
	if fn.Pkg() == nil {
		return ""
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		if n := named(sig.Recv().Type()); n != nil {
			return fn.Pkg().Path() + "." + n.Obj().Name() + "." + fn.Name()
		}
		return fn.Pkg().Path() + ".?." + fn.Name()
	}
	return fn.Pkg().Path() + "." + fn.Name()
}

// method returns the method of the server a selector names, when it selects a method of a generated client.
func (s *scan) method(info *types.Info, sel *ast.SelectorExpr) string {
	var fn *types.Func
	var on types.Type
	if chosen := info.Selections[sel]; chosen != nil {
		fn, _ = chosen.Obj().(*types.Func)
		on = chosen.Recv()
	} else {
		fn, _ = info.Uses[sel.Sel].(*types.Func)
	}
	if fn == nil {
		return ""
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		if service := s.clients[nameOf(sig.Recv().Type())]; service != "" {
			return service + "/" + fn.Name()
		}
	}
	if service := s.clients[nameOf(on)]; service != "" {
		return service + "/" + fn.Name()
	}
	return ""
}

// followed reports whether the scan follows calls into a package: the SDK and the clients.
func followed(path string) bool { return path == srv || strings.HasPrefix(path, cli+"/") }

// clientOf returns the client a package of this repository belongs to, empty for a package of none. The terminal client's own test
// support is not part of it.
func clientOf(path string) string {
	inside, ok := strings.CutPrefix(path, cli+"/internal/tui")
	if !ok || strings.HasPrefix(inside, "/internal/") || inside != "" && inside[0] != '/' {
		return ""
	}
	return terminal
}

// calls records what each declaration of a package names: methods of the server, and functions of the SDK and the clients.
func (s *scan) calls(c *checked) {
	if !followed(c.path) {
		return
	}
	client := clientOf(c.path)
	for _, f := range c.files {
		for _, d := range f.Decls {
			node := c.path + ".<package>"
			if fn, ok := d.(*ast.FuncDecl); ok {
				if o, ok := c.info.Defs[fn.Name].(*types.Func); ok {
					node = key(o)
				}
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					m := s.method(c.info, n)
					if m == "" {
						break
					}
					if s.direct[node] == nil {
						s.direct[node] = map[string]string{}
					}
					s.direct[node][m] = s.where(n.Pos())
					if client != "" {
						s.reach(client, m, s.where(n.Pos()))
					}
				case *ast.Ident:
					to := ""
					switch o := c.info.Uses[n].(type) {
					case *types.Func:
						if o.Pkg() != nil && followed(o.Pkg().Path()) {
							to = key(o)
							if client != "" && o.Pkg().Path() == srv && o.Exported() {
								s.sdkUsed[strings.TrimPrefix(to, srv+".")] = true
							}
						}
					case *types.Var:
						if o.Pkg() != nil && followed(o.Pkg().Path()) && o.Parent() == o.Pkg().Scope() {
							to = o.Pkg().Path() + ".<package>"
						}
					}
					if to != "" {
						if s.edges[node] == nil {
							s.edges[node] = map[string]bool{}
						}
						s.edges[node][to] = true
					}
				}
				return true
			})
		}
	}
}

func (s *scan) reach(client, method, at string) {
	if _, known := s.reached[client][method]; !known {
		s.reached[client][method] = at
	}
}

// inSDK reports whether a function is one of the SDK's root package.
func inSDK(fn string) bool { return strings.HasPrefix(fn, srv+".") }

// through returns the methods a function reaches by itself and through the functions of the SDK it names.
func (s *scan) through(fn string) map[string]string {
	got, done := map[string]string{}, map[string]bool{}
	var follow func(string)
	follow = func(fn string) {
		if done[fn] {
			return
		}
		done[fn] = true
		for m, at := range s.direct[fn] {
			if _, known := got[m]; !known {
				got[m] = at
			}
		}
		for next := range s.edges[fn] {
			if inSDK(next) {
				follow(next)
			}
		}
	}
	follow(fn)
	return got
}

// closeOver works out what the SDK's exported functions reach, and adds to each client what the SDK functions it names reach.
func (s *scan) closeOver(read []*checked) {
	for _, c := range read {
		client := clientOf(c.path)
		for _, f := range c.files {
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok {
					continue
				}
				o, ok := c.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				if c.path == srv && o.Exported() {
					sig := o.Type().(*types.Signature)
					if on := named(recvType(sig)); sig.Recv() == nil || on != nil && on.Obj().Exported() {
						s.sdk[strings.TrimPrefix(key(o), srv+".")] = slices.Sorted(maps.Keys(s.through(key(o))))
					}
				}
			}
			if client == "" {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				if o, ok := c.info.Uses[id].(*types.Func); ok && o.Pkg() != nil && o.Pkg().Path() == srv {
					for m := range s.through(key(o)) {
						s.reach(client, m, s.where(id.Pos())+" through "+strings.TrimPrefix(key(o), srv+"."))
					}
				}
				return true
			})
		}
	}
}

func recvType(sig *types.Signature) types.Type {
	if sig.Recv() == nil {
		return nil
	}
	return sig.Recv().Type()
}

// mountsOf records where a package of the server mounts a service, and what stands behind each of its methods.
func (s *scan) mountsOf(c *checked) {
	if !strings.HasPrefix(c.path, srv+"/internal/") {
		return
	}
	bodies := map[string]*ast.FuncDecl{}
	for _, f := range c.files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok {
				if o, ok := c.info.Defs[fn.Name].(*types.Func); ok {
					bodies[key(o)] = fn
				}
			}
		}
	}
	for _, f := range c.files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			fn, _ := c.info.Uses[sel.Sel].(*types.Func)
			base, isRegister := strings.CutPrefix(sel.Sel.Name, "Register")
			if fn == nil || fn.Pkg() == nil || !isRegister {
				return true
			}
			service := s.handlers[fn.Pkg().Path()+"."+base]
			wanted, _ := fn.Pkg().Scope().Lookup(base).(*types.TypeName)
			given := c.info.TypeOf(call.Args[1])
			if service == "" || wanted == nil || given == nil {
				return true
			}
			inside := strings.TrimPrefix(c.path, srv+"/")
			s.mounts[inside] = append(s.mounts[inside], service)
			for want := range wanted.Type().Underlying().(*types.Interface).Methods() {
				got, _, _ := types.LookupFieldOrMethod(given, true, want.Pkg(), want.Name())
				has, ok := got.(*types.Func)
				if !ok || strings.HasPrefix(strings.TrimPrefix(nameOf(recvType(has.Type().(*types.Signature))), fn.Pkg().Path()+"."), "Unimplemented") {
					continue // The generated stand-in answers: the server does not have the method.
				}
				h := handled{at: s.where(has.Pos())}
				if body := bodies[key(has)]; body != nil && body.Body != nil {
					h.lines = s.fset.Position(body.Body.End()).Line - s.fset.Position(body.Body.Pos()).Line + 1
					ast.Inspect(body.Body, func(n ast.Node) bool {
						if id, ok := n.(*ast.Ident); ok && id.Name == "CodeUnimplemented" {
							h.conditional = true
						}
						return true
					})
				}
				s.mounted[service+"/"+want.Name()] = h
			}
			return true
		})
	}
}

var (
	jsImport  = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*'(?:\.\./|\./)+gen/(\w+)\.js'`)
	jsUse     = regexp.MustCompile(`\b([A-Z]\w*Service)\.([A-Z]\w*)\b`)
	jsService = regexp.MustCompile(`service\('([\w.]+)', \{`)
	jsComment = regexp.MustCompile(`(?s)/\*.*?\*/|(^|[^:'"])//[^\n]*`)
)

// webCalls finds the methods the web client's own files name. A call there is written as the generated function, Service.Method(...).
func (s *scan) webCalls() error {
	root := filepath.Join(s.pkgs[cli+"/internal/web"].Dir, "app", "js")
	full := map[string]string{} // The full name of a service, by its generated file and its short name.
	generated, err := os.ReadDir(filepath.Join(root, "gen"))
	if err != nil {
		return err
	}
	for _, entry := range generated {
		if module, ok := strings.CutSuffix(entry.Name(), ".js"); ok {
			text, _ := os.ReadFile(filepath.Join(root, "gen", entry.Name()))
			for _, found := range jsService.FindAllSubmatch(text, -1) {
				name := string(found[1])
				full[module+" "+name[strings.LastIndexByte(name, '.')+1:]] = name
			}
		}
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		inside, _ := filepath.Rel(root, path)
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") || strings.HasPrefix(inside, "gen"+string(filepath.Separator)) {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := jsComment.ReplaceAllString(string(data), "$1")
		services := map[string]string{}
		for _, found := range jsImport.FindAllStringSubmatch(text, -1) {
			for name := range strings.SplitSeq(found[1], ",") {
				name, _, _ = strings.Cut(strings.TrimSpace(name), " as ")
				if of := full[found[2]+" "+name]; of != "" {
					services[name] = of
				}
			}
		}
		for _, found := range jsUse.FindAllStringSubmatch(text, -1) {
			if service := services[found[1]]; service != "" && slices.Contains(s.services[service], found[2]) {
				s.reach(web, service+"/"+found[2], "internal/web/app/js/"+filepath.ToSlash(inside))
			}
		}
		return nil
	})
}

// exclusions reads the methods a client leaves out on purpose, with the reason of each.
func exclusions(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	all := map[string]string{}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := strings.TrimSpace(lines.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			method, reason, _ := strings.Cut(line, " ")
			all[method] = reason
		}
	}
	return all, nil
}

var owner = regexp.MustCompile(`\{(window|"[\w-]+"), "([\w-]+)", "([\w.]+)", (nil|\[\]string\{[^}]*\})\}`)

// places reads the place and the page that have each method, from the table the terminal client's own check goes by.
func (s *scan) places() (func(method string) (place, page string), error) {
	text, err := os.ReadFile(filepath.Join(s.pkgs[cli+"/internal/tui"].Dir, "coverage_test.go"))
	if err != nil {
		return nil, err
	}
	whole, split := map[string][2]string{}, map[string][2]string{}
	for _, found := range owner.FindAllStringSubmatch(string(text), -1) {
		at := [2]string{strings.Trim(found[1], `"`), found[2]}
		if found[4] == "nil" {
			whole[found[3]] = at
			continue
		}
		for _, name := range regexp.MustCompile(`"(\w+)"`).FindAllStringSubmatch(found[4], -1) {
			split[found[3]+"/"+name[1]] = at
		}
	}
	return func(method string) (string, string) {
		service, _, _ := strings.Cut(method, "/")
		at, ok := split[method]
		if !ok {
			at, ok = whole[service]
		}
		if !ok {
			return "(no owner)", ""
		}
		return at[0], at[1]
	}, nil
}

var (
	route   = regexp.MustCompile(`Method:\s*(?:http\.Method(\w+)|"(\w+)")\s*,\s*Path:\s*"([^"]+)"`)
	toolset = regexp.MustCompile(`\bToolset:`)
	command = regexp.MustCompile(`slash\.Command\{`)
)

// units measures each package of the server and each plugin: its size, the services it mounts or is linked to, and its other ways in.
func (s *scan) units() (packages []*unit, kinds map[string][]*unit, err error) {
	under := func(path, of string) bool { return path == of || strings.HasPrefix(path, of+"/") }
	unitOf := func(path string) string {
		parts := strings.Split(strings.TrimPrefix(strings.TrimPrefix(path, srv), "/"), "/")
		switch {
		case parts[0] == "":
			return "(SDK)"
		case len(parts) >= 5 && strings.Join(parts[:3], "/") == "internal/plugins/defaults":
			return parts[3] + "/" + parts[4]
		case parts[0] == "internal" && len(parts) > 1:
			return parts[1]
		}
		return strings.Join(parts[:min(2, len(parts))], "/")
	}
	measure := func(path string) (*unit, error) {
		u := &unit{path: path}
		if p := s.pkgs[srv+"/"+path]; p != nil {
			u.doc = strings.TrimSpace(regexp.MustCompile(`^Package \w+ `).ReplaceAllString(p.Doc, ""))
		}
		users := map[string]bool{}
		for from, p := range s.pkgs {
			inside, ok := strings.CutPrefix(from, srv)
			if inside = strings.TrimPrefix(inside, "/"); !ok || under(inside, path) {
				continue
			}
			if slices.ContainsFunc(p.Imports, func(to string) bool { return under(strings.TrimPrefix(to, srv+"/"), path) }) {
				users[unitOf(from)] = true
				u.through = append(u.through, s.mounts[inside]...)
			}
		}
		for inside, services := range s.mounts {
			if under(inside, path) {
				u.own = append(u.own, services...)
			}
		}
		slices.Sort(u.own)
		slices.Sort(u.through)
		u.through, u.users = slices.Compact(u.through), slices.Sorted(maps.Keys(users))
		return u, filepath.WalkDir(filepath.Join(s.server, path), func(file string, d fs.DirEntry, err error) error {
			name := d.Name()
			if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".pb.go") {
				return err
			}
			text, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			u.lines += strings.Count(string(text), "\n")
			u.http += len(route.FindAll(text, -1))
			u.slash += len(command.FindAll(text, -1))
			if strings.Contains(string(text), "tools.Def") {
				u.tools += len(toolset.FindAll(text, -1))
			}
			return nil
		})
	}
	dirs := func(path string) ([]string, error) {
		entries, err := os.ReadDir(filepath.Join(s.server, path))
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		return names, err
	}
	top, err := dirs("internal")
	if err != nil {
		return nil, nil, err
	}
	for _, name := range top {
		if name == "plugins" {
			continue
		}
		u, err := measure("internal/" + name)
		if err != nil {
			return nil, nil, err
		}
		packages = append(packages, u)
	}
	kinds = map[string][]*unit{}
	kindNames, err := dirs("internal/plugins/defaults")
	if err != nil {
		return nil, nil, err
	}
	for _, kind := range kindNames {
		names, err := dirs("internal/plugins/defaults/" + kind)
		if err != nil {
			return nil, nil, err
		}
		for _, name := range names {
			u, err := measure("internal/plugins/defaults/" + kind + "/" + name)
			if err != nil {
				return nil, nil, err
			}
			kinds[kind] = append(kinds[kind], u)
		}
	}
	return packages, kinds, nil
}

// short leaves the common start of a service's name out.
func short(name string) string { return strings.TrimPrefix(name, "icebath.") }

// last returns the service's own name, without its package.
func last(service string) string { return service[strings.LastIndexByte(service, '.')+1:] }

// byService counts methods by their service and writes the largest counts first.
func byService(methods []string, most int) string {
	counts := map[string]int{}
	for _, m := range methods {
		service, _, _ := strings.Cut(m, "/")
		counts[last(service)]++
	}
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b)) })
	var parts []string
	for _, name := range names[:min(most, len(names))] {
		parts = append(parts, fmt.Sprintf("%s %d", name, counts[name]))
	}
	if len(names) > most {
		parts = append(parts, fmt.Sprintf("and %d more services", len(names)-most))
	}
	return cmp.Or(strings.Join(parts, ", "), "none")
}

// write puts the map and the table of every method into docs.
func (s *scan) write() error {
	root := filepath.Join(s.pkgs[cli+"/cmd/icebath"].Dir, "..", "..")
	placeOf, err := s.places()
	if err != nil {
		return err
	}
	left := map[string]map[string]string{}
	for client, dir := range map[string]string{terminal: "tui", web: "web"} {
		if left[client], err = exclusions(filepath.Join(root, "internal", dir, "testdata", "exclusions.txt")); err != nil {
			return err
		}
	}
	var methods []string
	for service, names := range s.services {
		for _, name := range names {
			methods = append(methods, service+"/"+name)
		}
	}
	slices.Sort(methods)
	helpers := map[string][]string{}
	for fn, reaches := range s.sdk {
		for _, m := range reaches {
			helpers[m] = append(helpers[m], fn)
		}
	}
	has := func(client string) func(string) bool {
		return func(m string) bool { _, ok := s.reached[client][m]; return ok }
	}
	inTerminal, inWeb := has(terminal), has(web)
	count := func(of []string, keep func(string) bool) (n int) {
		for _, m := range of {
			if keep(m) {
				n++
			}
		}
		return n
	}
	only := func(keep func(string) bool) (out []string) {
		for _, m := range methods {
			if keep(m) {
				out = append(out, m)
			}
		}
		return out
	}

	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		return err
	}
	table, err := os.Create(filepath.Join(root, "docs", "feature-map-methods.csv"))
	if err != nil {
		return err
	}
	defer table.Close()
	rows := csv.NewWriter(table)
	rows.Write([]string{"place", "page", "service", "method", "kind", "server", "sdk", "terminal", "terminal leaves it out", "web", "web leaves it out"})
	for _, m := range methods {
		service, name, _ := strings.Cut(m, "/")
		place, page := placeOf(m)
		slices.Sort(helpers[m])
		at := cmp.Or(s.mounted[m].at, "NOT MOUNTED")
		rows.Write([]string{place, page, short(service), name, s.kinds[m], at, strings.Join(helpers[m], " "), s.reached[terminal][m], left[terminal][m],
			s.reached[web][m], left[web][m]})
	}
	if rows.Flush(); rows.Error() != nil {
		return rows.Error()
	}

	packages, kinds, err := s.units()
	if err != nil {
		return err
	}
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	total := len(methods)
	wrapped := count(methods, func(m string) bool { return len(helpers[m]) > 0 })
	silent := 0
	for _, reaches := range s.sdk {
		if len(reaches) == 0 {
			silent++
		}
	}
	nowhere := only(func(m string) bool { return !inTerminal(m) && !inWeb(m) })
	serverLines := 0
	plugins := 0
	for _, u := range packages {
		serverLines += u.lines
	}
	for _, of := range kinds {
		plugins += len(of)
		for _, u := range of {
			serverLines += u.lines
		}
	}

	line("# icebath: what the server has, and what each layer above it reaches\n")
	line("Written by `go run -tags goolm ./internal/featuremap` from the source of both repositories. Do not edit it: run the command again.")
	line("\"Reaches\" means that code names the method of the server, directly or through a function of the SDK. It does not say that the")
	line("control is right. Every method is a row of `feature-map-methods.csv` beside this file.\n")
	line("## The layers\n")
	line("| Layer | What it is | Size | Loses from the layer below | Adds |")
	line("|---|---|---|---|---|")
	line("| Server | `icebath-server/internal`: %d packages and %d plugins of %d kinds | %d lines | | |", len(packages), plugins, len(kinds), serverLines)
	line("| RPC | %d services with %d methods | %d mounted | see the packages without a service below | |", len(s.services), total, len(s.mounted))
	line("| SDK | the root package of icebath-server, %d exported functions | wraps %d methods | %d methods have no function: a client uses the generated client on `Client.Conn()` | %d functions that call no method |",
		len(s.sdk), wrapped, total-wrapped, silent)
	line("| `cmd/icebath` | the program: the terminal client in a terminal, else the server with the web client's files | | a command line: it reads no arguments, and neither does the server | |")
	line("| Terminal client | `internal/tui` | reaches %d | leaves %d out on purpose, %d of them to the browser | |", len(s.reached[terminal]), len(left[terminal]),
		count(slices.Collect(maps.Keys(left[terminal])), func(m string) bool { return strings.HasPrefix(left[terminal][m], "web:") }))
	line("| Web client | `internal/web` | reaches %d | leaves %d out on purpose | %d methods the terminal client does not reach |", len(s.reached[web]), len(left[web]),
		len(only(func(m string) bool { return inWeb(m) && !inTerminal(m) })))
	line("| Both clients | | reach %d of %d | **%d methods have no client** | |\n", total-len(nowhere), total, len(nowhere))

	line("## Every service against each layer\n")
	line("By the place that has it in `internal/tui/coverage_test.go`.\n")
	line("| Place | Service | Methods | SDK | Terminal | Web | No client |")
	line("|---|---|---:|---:|---:|---:|---:|")
	byPlace := map[string][]string{}
	for service := range s.services {
		place, _ := placeOf(service + "/")
		byPlace[place] = append(byPlace[place], service)
	}
	all := [5]int{}
	blank := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprint(n)
	}
	for _, place := range []string{"chat", "tasks", "automations", "messaging", "toolbox", "models", "safety", "system", "settings", "window", "(no owner)"} {
		services := byPlace[place]
		if len(services) == 0 {
			continue
		}
		slices.SortFunc(services, func(a, b string) int {
			return cmp.Or(cmp.Compare(len(s.services[b]), len(s.services[a])), cmp.Compare(a, b))
		})
		sum := [5]int{}
		for _, service := range services {
			var of []string
			for _, name := range s.services[service] {
				of = append(of, service+"/"+name)
			}
			row := [5]int{len(of), count(of, func(m string) bool { return len(helpers[m]) > 0 }), count(of, inTerminal), count(of, inWeb),
				count(of, func(m string) bool { return !inTerminal(m) && !inWeb(m) })}
			line("| %s | %s | %d | %s | %s | %s | %s |", place, short(service), row[0], blank(row[1]), blank(row[2]), blank(row[3]), blank(row[4]))
			for i := range row {
				sum[i] += row[i]
				all[i] += row[i]
			}
		}
		line("| **%s** | | **%d** | **%d** | **%d** | **%d** | **%d** |", place, sum[0], sum[1], sum[2], sum[3], sum[4])
	}
	line("| **all** | | **%d** | **%d** | **%d** | **%d** | **%d** |\n", all[0], all[1], all[2], all[3], all[4])

	line("## What each client lacks\n")
	line("- **No client** (%d): %s.", len(nowhere), byService(nowhere, 20))
	line("- **Only the web client** (%d): %s.", len(only(func(m string) bool { return inWeb(m) && !inTerminal(m) })),
		byService(only(func(m string) bool { return inWeb(m) && !inTerminal(m) }), 14))
	line("- **Only the terminal client** (%d): %s.", len(only(func(m string) bool { return inTerminal(m) && !inWeb(m) })),
		byService(only(func(m string) bool { return inTerminal(m) && !inWeb(m) }), 14))
	for _, client := range []string{terminal, web} {
		stray := only(func(m string) bool { return !has(client)(m) && left[client][m] == "" })
		line("- **The %s client neither reaches nor leaves out** (%d): %s.", client, len(stray), byService(stray, 14))
	}
	var unused []string
	for fn, reaches := range s.sdk {
		if !s.sdkUsed[fn] && len(reaches) > 0 {
			unused = append(unused, "`"+fn+"`")
		}
	}
	slices.Sort(unused)
	line("- **Functions of the SDK that reach the server and that the terminal client does not name** (%d): %s.\n", len(unused), cmp.Or(strings.Join(unused, ", "), "none"))

	line("## Methods that can answer \"not implemented\"\n")
	for _, m := range methods {
		if h, ok := s.mounted[m]; !ok {
			line("- `%s` is not mounted.", short(m))
		} else if h.conditional {
			line("- `%s` at `%s`, in some case.", short(m), h.at)
		}
	}
	line("")

	line("## The server's packages and the way into each\n")
	line("`own`: the package mounts a service. `linked`: it mounts none, and a package that mounts one imports it, which says where to look and")
	line("not that every feature inside has a method. `none`: neither. Tools are what the model can call, slash is what a person can type, and HTTP")
	line("is the plain HTTP API. The three counts are the ones written out in source, and more are made as the server runs.\n")
	line("| Package | Lines | Way in | Services | Tools | Slash | HTTP | What it says it is |")
	line("|---|---:|---|---|---:|---:|---:|---|")
	way := func(u *unit) (string, []string) {
		switch {
		case len(u.own) > 0:
			return "own", u.own
		case len(u.through) > 0:
			return "linked", u.through
		}
		return "none", nil
	}
	rank := map[string]int{"none": 0, "linked": 1, "own": 2}
	slices.SortFunc(packages, func(a, b *unit) int {
		wa, _ := way(a)
		wb, _ := way(b)
		return cmp.Or(cmp.Compare(rank[wa], rank[wb]), cmp.Compare(b.lines, a.lines))
	})
	for _, u := range packages {
		in, services := way(u)
		names := make([]string, 0, 4)
		for _, service := range services[:min(4, len(services))] {
			names = append(names, last(service))
		}
		if len(services) > 4 {
			names = append(names, fmt.Sprintf("+%d", len(services)-4))
		}
		about := u.doc
		if in == "none" {
			about = strings.TrimSpace(about + " Used by: " + strings.Join(u.users[:min(6, len(u.users))], ", ") + ".")
		}
		if len(about) > 160 {
			about = about[:160]
		}
		line("| `%s` | %d | %s | %s | %s | %s | %s | %s |", strings.TrimPrefix(u.path, "internal/"), u.lines, in, strings.Join(names, ", "), blank(u.tools), blank(u.slash),
			blank(u.http), strings.ReplaceAll(about, "|", "/"))
	}
	line("\n### Plugins by kind\n")
	line("| Kind | Plugins | Lines | With a service | With tools | With HTTP | Services | Without a service |")
	line("|---|---:|---:|---:|---:|---:|---|---|")
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		var lines, own, tools, routes int
		var services, without []string
		for _, u := range kinds[kind] {
			lines += u.lines
			if len(u.own) > 0 {
				own++
			} else {
				without = append(without, filepath.Base(u.path))
			}
			if u.tools > 0 {
				tools++
			}
			if u.http > 0 {
				routes++
			}
			for _, service := range u.own {
				services = append(services, last(service))
			}
		}
		slices.Sort(services)
		line("| %s | %d | %d | %s | %s | %s | %s | %s |", kind, len(kinds[kind]), lines, blank(own), blank(tools), blank(routes), strings.Join(slices.Compact(services), ", "),
			strings.Join(without, ", "))
	}
	if s.failed > 0 {
		line("\n%d type errors were met while reading, so some counts may be low.", s.failed)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "FEATURE_MAP.md"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("%d methods: the terminal client reaches %d, the web client %d, no client %d. Wrote docs/FEATURE_MAP.md and docs/feature-map-methods.csv.\n",
		total, len(s.reached[terminal]), len(s.reached[web]), len(nowhere))
	return nil
}
