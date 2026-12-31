// Gen writes the browser client's typed RPC client, app/js/gen, from the server's API: one JavaScript module and one declaration file
// for each proto package, with a function for every method and the comments of the protos as documentation.
//
// The API comes from the descriptors compiled into the server's own Go package. They are what the server serves, with every option typed,
// so the client cannot be generated from other protos than the server was built with. The comments come from the .proto files of the same
// module, because protoc leaves comments out of the descriptors.
//
// Run it with go generate ./internal/web after the server's module changes. The same input gives the same bytes. Another folder to write to can
// be given, which TestGenerated does to compare.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const module = "github.com/lotekrelay/icebath-server/v2"

func main() {
	dir := "app/js/gen"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := run(dir); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	protos, err := protoDir()
	if err != nil {
		return err
	}
	files, err := Generate(protos)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	old, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range old {
		if _, kept := files[entry.Name()]; !kept {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// protoDir returns the proto folder of the server's module, wherever the build takes the module from.
func protoDir() (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", module).Output()
	if err != nil {
		return "", fmt.Errorf("the folder of %s was not found: %w", module, err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "proto"), nil
}
