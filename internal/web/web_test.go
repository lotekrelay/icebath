package web

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// TestServed gives the embedded files to the server a terminal client starts inside its own process (icebath.Connect), and loads every one of
// them from it over HTTP, the way a browser does. The other tests of this package do the same with a server that is a process of its own.
func TestServed(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	root := scratch(t)
	if err := isolate(root, func(name, value string) error { t.Setenv(name, value); return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client, err := icebath.Connect(ctx, icebath.ConnectOptions{Dir: root + "/own", Client: terminal, Server: icebath.ServerOptions{Webapp: files}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	webapp := webappv1connect.NewWebappServiceClient(client.Conn())
	turned, err := webapp.Turn(ctx, &webappv1.TurnRequest{On: true})
	if err != nil {
		t.Fatal(err)
	}
	if !turned.GetWebapp().GetAvailable() {
		t.Fatalf("The server says it has no web client: %s", turned.GetWebapp().GetProblem())
	}
	address := turned.GetWebapp().GetAddress()
	get := func(name, accept string) (*http.Response, []byte) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(address, "/")+"/"+name, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Accept", accept)
		answer, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer, body
	}
	kinds := map[string]string{".js": "javascript", ".css": "text/css", ".html": "text/html", ".svg": "image/svg+xml", ".jpg": "image/jpeg", ".woff2": "font/woff2", ".txt": "text/plain"}
	count := 0
	err = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		count++
		want, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		answer, body := get(name, "*/*")
		if answer.StatusCode != http.StatusOK || !bytes.Equal(body, want) {
			t.Errorf("%s answers %s with %d bytes. It has %d.", name, answer.Status, len(body), len(want))
		}
		if kind := kinds[path.Ext(name)]; kind == "" || !strings.Contains(answer.Header.Get("Content-Type"), kind) {
			t.Errorf("%s is served as %q.", name, answer.Header.Get("Content-Type"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 150 {
		t.Errorf("Only %d files are embedded.", count)
	}
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "launch", "general/agent", "chat/some-session"} {
		if answer, body := get(name, "text/html"); answer.StatusCode != http.StatusOK || !bytes.Equal(body, page) {
			t.Errorf("/webapp/%s answers %s and not the page.", name, answer.Status)
		}
	}
	if answer, _ := get("js/gen/config.d.ts", "*/*"); answer.StatusCode != http.StatusNotFound {
		t.Errorf("A declaration file answers %s. Those are for editors and stay out of the program.", answer.Status)
	}
}

// TestNothingInline looks for what the server's content security policy refuses without a word: inline scripts and styles, and data
// addresses.
func TestNothingInline(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	err = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasPrefix(name, "js/gen/") {
			return err
		}
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		var refused []string
		switch path.Ext(name) {
		case ".css":
			refused = []string{"data:", "@import", "http://", "https://"}
		case ".html":
			refused = []string{"<style", "style=", "<script>", "onclick=", "data:", "http://", "https://"}
		case ".js":
			refused = []string{"innerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "setAttribute('style'"}
		}
		for _, words := range refused {
			if bytes.Contains(text, []byte(words)) {
				t.Errorf("%s has %q, which the server's content security policy or this client's rules refuse.", name, words)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
