package link

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
)

// framed is one message of a stream as it travels, with what the last one says about the end.
func framed(last bool, body string) []byte {
	head := make([]byte, 5)
	if last {
		head[0] = 2
	}
	binary.BigEndian.PutUint32(head[1:], uint32(len(body)))
	return append(head, body...)
}

// TestABrokenConnectionReadsAsOne reads a stream through a proxy on loopback that breaks the connection after the first message, over
// HTTP/1 and HTTP/2, and one the server ends with words of its own.
func TestABrokenConnectionReadsAsOne(t *testing.T) {
	const full = "The disk is full, so the backup stopped."
	for name, test := range map[string]struct {
		http2, breaks bool
		want          string
	}{
		"cut over HTTP/1":              {false, true, cutShort},
		"cut over HTTP/2":              {true, true, cutShort},
		"the server's words on HTTP/1": {false, false, full},
		"the server's words on HTTP/2": {true, false, full},
	} {
		t.Run(name, func(t *testing.T) {
			read := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
				_, _ = w.Write(framed(false, ""))
				w.(http.Flusher).Flush()
				if !test.breaks {
					_, _ = w.Write(framed(true, `{"error":{"code":"internal","message":"`+full+`"}}`))
					return
				}
				<-read
				panic(http.ErrAbortHandler)
			}))
			t.Cleanup(server.Close)
			behind, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := httptest.NewUnstartedServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(behind) }, FlushInterval: -1})
			proxy.EnableHTTP2 = test.http2
			proxy.StartTLS()
			t.Cleanup(proxy.Close)

			stream, err := backupv1connect.NewBackupServiceClient(connect.NewClient(connecthttp.NewTransport(proxy.Client(), proxy.URL))).
				Download(t.Context(), &backupv1.DownloadRequest{})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if _, err := stream.Receive(); err != nil {
				t.Fatalf("The first message should arrive: %v", err)
			}
			close(read)
			_, err = stream.Receive()
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("The stream should fail, not end with %v.", err)
			}
			out := refused(err, nil)
			if out.Said != test.want || out.Tone != Broke || !errors.Is(out.Err, err) {
				t.Fatalf("It says %q for the error %v (%s).", out.Said, err, connect.CodeOf(err))
			}
		})
	}
}

// TestOtherErrorsKeepTheirWords holds the sentences of the client library and of code that is not the network's.
func TestOtherErrorsKeepTheirWords(t *testing.T) {
	for _, err := range []error{
		connect.NewError(connect.CodeUnavailable, "The server is starting."),
		connect.NewError(connect.CodeInternal, "The note cannot be read.").WithCause(errors.New("a bad byte")),
		connect.NewError(connect.CodeUnavailable, "It did not start again in time.").WithCause(io.ErrUnexpectedEOF),
		connect.NewError(connect.CodeInvalidArgument, "unexpected EOF").WithCause(io.ErrUnexpectedEOF),
	} {
		failure, _ := errors.AsType[*connect.Error](err)
		if got := Sentence(err); got != failure.Message() {
			t.Errorf("%q became %q.", failure.Message(), got)
		}
	}
	if got := Sentence(connect.NewError(connect.CodeUnavailable, "x").WithCause(icebath.ErrMoved)); got == cutShort || got == "x" {
		t.Errorf("A move reads %q.", got)
	}
	if out := refused(context.Canceled, nil); out.Said != "Stopped." {
		t.Errorf("What the person stopped reads %q.", out.Said)
	}
}
