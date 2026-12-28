// Package protodoc has the comments from the server's proto files, which the generated Go code drops. They describe every service,
// call, message, field and enum value, and are looked up by full name. The client shows them beside the forms and answers it builds
// from the descriptors.
package protodoc

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"io"
	"sync"

	"google.golang.org/protobuf/reflect/protoreflect"
)

//go:generate go run gen.go

//go:embed docs.json.gz
var packed []byte

var docs = sync.OnceValue(func() map[string]string {
	all := map[string]string{}
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return all
	}
	plain, err := io.ReadAll(zip)
	if err != nil {
		return all
	}
	_ = json.Unmarshal(plain, &all)
	return all
})

// Named returns the proto comment for a full name, such as icebath.pause.v1.PauseRequest.request_id. It returns an empty string when
// the name has no comment.
func Named(name protoreflect.FullName) string {
	return docs()[string(name)]
}

// For returns a descriptor's proto comment.
func For(d protoreflect.Descriptor) string {
	if d == nil {
		return ""
	}
	return Named(d.FullName())
}
