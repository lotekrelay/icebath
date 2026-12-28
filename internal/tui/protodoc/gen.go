//go:build ignore

// Command gen writes docs.json.gz from the comments in the server's proto files. Run it with go generate in this folder. It asks buf
// to build the proto folder's descriptors in the icebath-server module that go.mod or go.work points to.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/lotekrelay/icebath-server/v2").Output()
	if err != nil {
		return fmt.Errorf("finding the icebath-server module: %w", err)
	}
	tmp, err := os.MkdirTemp("", "protodoc")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	image := filepath.Join(tmp, "image.binpb")
	build := exec.Command("buf", "build", filepath.Join(strings.TrimSpace(string(dir)), "proto"), "-o", image)
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("building the descriptors with buf: %w", err)
	}
	raw, err := os.ReadFile(image)
	if err != nil {
		return err
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &set); err != nil {
		return err
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return err
	}
	docs := map[string]string{}
	files.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(file.Package()), "icebath.") {
			return true
		}
		note := func(d protoreflect.Descriptor) {
			text := strings.TrimSpace(file.SourceLocations().ByDescriptor(d).LeadingComments)
			if text == "" {
				text = strings.TrimSpace(file.SourceLocations().ByDescriptor(d).TrailingComments)
			}
			if text != "" {
				docs[string(d.FullName())] = strings.Join(strings.Fields(text), " ")
			}
		}
		var messages func(protoreflect.MessageDescriptors)
		enums := func(all protoreflect.EnumDescriptors) {
			for i := range all.Len() {
				note(all.Get(i))
				for j := range all.Get(i).Values().Len() {
					note(all.Get(i).Values().Get(j))
				}
			}
		}
		messages = func(all protoreflect.MessageDescriptors) {
			for i := range all.Len() {
				m := all.Get(i)
				note(m)
				for j := range m.Fields().Len() {
					note(m.Fields().Get(j))
				}
				for j := range m.Oneofs().Len() {
					note(m.Oneofs().Get(j))
				}
				enums(m.Enums())
				messages(m.Messages())
			}
		}
		messages(file.Messages())
		enums(file.Enums())
		for i := range file.Services().Len() {
			s := file.Services().Get(i)
			note(s)
			for j := range s.Methods().Len() {
				note(s.Methods().Get(j))
			}
		}
		return true
	})
	plain, err := json.Marshal(docs)
	if err != nil {
		return err
	}
	var packed bytes.Buffer
	zip, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zip.Write(plain); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	fmt.Printf("%d comments, %d bytes packed\n", len(docs), packed.Len())
	return os.WriteFile("docs.json.gz", packed.Bytes(), 0o644)
}
