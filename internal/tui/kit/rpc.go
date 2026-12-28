package kit

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/options/v1"
)

// Services returns every server service that this program knows, sorted by name.
var Services = sync.OnceValue(func() []protoreflect.ServiceDescriptor {
	var all []protoreflect.ServiceDescriptor
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(string(file.Package()), "icebath.") {
			for i := range file.Services().Len() {
				all = append(all, file.Services().Get(i))
			}
		}
		return true
	})
	sort.Slice(all, func(i, j int) bool { return all[i].FullName() < all[j].FullName() })
	return all
})

// Procedure returns a call's route, such as /icebath.pause.v1.PauseService/Get.
func Procedure(md protoreflect.MethodDescriptor) string {
	return "/" + string(md.Parent().FullName()) + "/" + string(md.Name())
}

// Long reports whether a call can run for minutes and so must not have a time limit.
func Long(md protoreflect.MethodDescriptor) bool {
	options, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || options == nil {
		return false
	}
	class, _ := proto.GetExtension(options, optionsv1.E_Call).(optionsv1.CallClass)
	return class == optionsv1.CallClass_CALL_CLASS_LONG
}

// Repeats reports whether a call may be sent again: "reads" if it does not change anything, "repeats" if sending it twice leaves
// the same state, and an empty string otherwise.
func Repeats(md protoreflect.MethodDescriptor) string {
	options, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || options == nil {
		return ""
	}
	switch options.GetIdempotencyLevel() {
	case descriptorpb.MethodOptions_NO_SIDE_EFFECTS:
		return "reads"
	case descriptorpb.MethodOptions_IDEMPOTENT:
		return "repeats"
	}
	return ""
}

// spec returns the details that the connection needs about a call.
func spec(md protoreflect.MethodDescriptor) connect.Spec {
	s := connect.Spec{Schema: md, Procedure: Procedure(md), StreamType: connect.StreamTypeUnary}
	switch {
	case md.IsStreamingClient() && md.IsStreamingServer():
		s.StreamType = connect.StreamTypeBidi
	case md.IsStreamingClient():
		s.StreamType = connect.StreamTypeClient
	case md.IsStreamingServer():
		s.StreamType = connect.StreamTypeServer
	}
	switch Repeats(md) {
	case "reads":
		s.IdempotencyLevel = connect.IdempotencyNoSideEffects
	case "repeats":
		s.IdempotencyLevel = connect.IdempotencyIdempotent
	}
	return s
}

// NewMessage returns an empty message for a descriptor, or nil if this program does not know the type.
func NewMessage(d protoreflect.MessageDescriptor) proto.Message {
	t, err := protoregistry.GlobalTypes.FindMessageByName(d.FullName())
	if err != nil {
		return nil
	}
	return t.New().Interface()
}

// Call makes a call that the program only knows by its descriptor. It passes every answer to each: a plain call's single answer, or
// every message in a server stream.
func (e *Env) Call(ctx context.Context, md protoreflect.MethodDescriptor, request proto.Message, each func(proto.Message)) error {
	if md.IsStreamingClient() {
		return errors.New(T("This call takes a stream of requests, which only its own view sends."))
	}
	if !md.IsStreamingServer() {
		answer := NewMessage(md.Output())
		if answer == nil {
			return errors.New(T("This program does not recognize this call's answer."))
		}
		if err := e.Conn().CallUnary(ctx, spec(md), request, answer); err != nil {
			return err
		}
		each(answer)
		return nil
	}
	stream, err := e.Conn().CallServerStream(ctx, spec(md), request)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		answer := NewMessage(md.Output())
		if answer == nil {
			return errors.New(T("This program does not recognize this call's answer."))
		}
		err := stream.Receive(answer)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		each(answer)
	}
}
