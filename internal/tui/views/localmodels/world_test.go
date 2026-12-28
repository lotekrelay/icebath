package localmodels

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// TestMain acts as the Codex program when a test runs this test binary in that role. Otherwise it runs the tests with a separate home
// folder and with a proxy that serves a model hub instead of the network.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version":
			fmt.Println("codex-cli 0.999.0")
			os.Exit(0)
		case "app-server":
			os.Exit(answerCodex(os.Stdin, os.Stdout))
		}
	}
	os.Exit(inWorld(m))
}

// inWorld runs the tests isolated from this computer's own files, tokens and network.
func inWorld(m *testing.M) int {
	dir, err := os.MkdirTemp("", "localmodels")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	certificate, authority := certified()
	file := filepath.Join(dir, "authority.pem")
	if err := os.WriteFile(file, authority, 0o600); err != nil {
		panic(err)
	}
	hub := httptest.NewUnstartedServer(http.HandlerFunc(answerHub))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
	hub.StartTLS()
	proxy := httptest.NewServer(tunnel(hub.Listener.Addr().String()))
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		os.Setenv(name, proxy.URL)
	}
	for name, value := range map[string]string{
		"HOME": dir, "USERPROFILE": dir, "CODEX_HOME": filepath.Join(dir, "codex"), "SSL_CERT_FILE": file, "NO_PROXY": "", "no_proxy": "",
		"HF_TOKEN": "", "HUGGING_FACE_HUB_TOKEN": "",
	} {
		os.Setenv(name, value)
	}
	if err := os.MkdirAll(filepath.Join(dir, "codex"), 0o700); err != nil {
		panic(err)
	}
	return m.Run()
}

// certified returns a certificate for the hub, and the PEM file that makes programs trust it.
func certified() (tls.Certificate, []byte) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test hub"}, DNSNames: []string{"huggingface.co"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// tunnel is a proxy that connects huggingface.co to the hub at address and refuses every other host.
func tunnel(address string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "huggingface.co:443" {
			http.Error(w, "There is no network in this test.", http.StatusForbidden)
			return
		}
		there, err := net.Dial("tcp", address)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		here, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			there.Close()
			return
		}
		fmt.Fprint(here, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() {
			io.Copy(there, here)
			there.Close()
		}()
		io.Copy(here, there)
		here.Close()
	})
}

// The hub's repositories. A download from stuckRepo starts and then waits until it is stopped.
const (
	quickRepo = "vendor/model-a-GGUF"
	stuckRepo = "vendor/model-b-GGUF"
)

// hubFiles maps each path to its file's data.
var hubFiles = map[string][]byte{
	quickRepo + "/model-a-Q4_K_M.gguf": weights("Model A", 15, 200<<10),
	quickRepo + "/model-a-Q8_0.gguf":   weights("Model A", 7, 400<<10),
	stuckRepo + "/model-b-Q4_K_M.gguf": weights("Model B", 15, 300<<10),
}

// answerHub answers requests like Hugging Face.
func answerHub(w http.ResponseWriter, r *http.Request) {
	send := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	rest, api := strings.CutPrefix(r.URL.Path, "/api/models")
	switch {
	case api && rest == "":
		all := []map[string]any{}
		for i, repo := range []string{quickRepo, stuckRepo} {
			if r.URL.Query().Has("filter") || !strings.Contains(repo, r.URL.Query().Get("search")) {
				continue
			}
			all = append(all, map[string]any{"id": repo, "downloads": 9000 - i*1000, "likes": 70, "lastModified": "2026-01-02T03:04:05.000Z",
				"gated": i == 1, "pipeline_tag": "text-generation"})
		}
		send(all)
	case api && strings.HasSuffix(rest, "/tree/main"):
		repo := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/tree/main")
		all := []map[string]any{}
		for path, data := range hubFiles {
			if name, ok := strings.CutPrefix(path, repo+"/"); ok {
				digest := sha256.Sum256(data)
				all = append(all, map[string]any{"type": "file", "path": name, "size": len(data),
					"lfs": map[string]any{"oid": hex.EncodeToString(digest[:]), "size": len(data)}})
			}
		}
		if len(all) == 0 {
			http.NotFound(w, r)
			return
		}
		send(all)
	case api:
		send(map[string]any{"sha": "main", "pipeline_tag": "text-generation", "cardData": map[string]any{"license": "license-a"}})
	default:
		repo, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/resolve/main/")
		data, ok := hubFiles[repo+"/"+name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		// The server reads the start of a file to learn what the model is. Any other request is a download.
		if repo == stuckRepo && r.Method == http.MethodGet && r.Header.Get("Range") != "bytes=0-65535" {
			<-r.Context().Done()
			return
		}
		http.ServeContent(w, r, name, time.Unix(1700000000, 0), bytes.NewReader(data))
	}
}

// weights returns a model file with a valid header, padded with zeros to size bytes.
func weights(name string, kind uint32, size int) []byte {
	var pairs, out bytes.Buffer
	n := 0
	number := func(w io.Writer, v any) { binary.Write(w, binary.LittleEndian, v) }
	text := func(w *bytes.Buffer, s string) {
		number(w, uint64(len(s)))
		w.WriteString(s)
	}
	str := func(key, value string) {
		text(&pairs, key)
		number(&pairs, uint32(8))
		text(&pairs, value)
		n++
	}
	u32 := func(key string, value uint32) {
		text(&pairs, key)
		number(&pairs, uint32(4))
		number(&pairs, value)
		n++
	}
	str("general.architecture", "arch-a")
	str("general.name", name)
	u32("general.file_type", kind)
	u32("arch-a.block_count", 2)
	u32("arch-a.context_length", 4096)
	u32("arch-a.embedding_length", 64)
	u32("arch-a.attention.head_count", 4)
	u32("arch-a.attention.head_count_kv", 2)
	str("tokenizer.ggml.model", "vocab-a")
	str("tokenizer.chat_template", "{% for m in messages %}{{ m.content }}{% endfor %}")
	out.WriteString("GGUF")
	number(&out, uint32(3))
	number(&out, uint64(1))
	number(&out, uint64(n))
	out.Write(pairs.Bytes())
	text(&out, "blk.0.attn_q.weight")
	number(&out, uint32(2))
	number(&out, uint64(64))
	number(&out, uint64(64))
	number(&out, uint32(0))
	number(&out, uint64(0))
	return append(out.Bytes(), make([]byte, max(size-out.Len(), 0))...)
}

// answerCodex acts as an app server. It reads calls from in and writes the answers to out until in ends. It keeps its account in the
// CODEX_HOME folder.
func answerCodex(in io.Reader, out io.Writer) int {
	kept := filepath.Join(os.Getenv("CODEX_HOME"), "test-account")
	send := func(v any) {
		line, _ := json.Marshal(v)
		out.Write(append(line, '\n'))
	}
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var call struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(lines.Bytes(), &call) != nil || len(call.ID) == 0 || call.Method == "" {
			continue
		}
		result := map[string]any{}
		var notice any
		switch call.Method {
		case "initialize":
			result["userAgent"] = "codex-test"
		case "account/read":
			result["requiresOpenaiAuth"] = true
			if _, err := os.Stat(kept); err == nil {
				result["account"] = map[string]any{"type": "chatgpt", "email": "me@example.com", "planType": "plan-a"}
			}
		case "account/rateLimits/read":
			result["rateLimits"] = map[string]any{"primary": map[string]any{"usedPercent": 42, "windowDurationMins": 300}}
		case "account/login/start":
			os.WriteFile(kept, nil, 0o600)
			result = map[string]any{"type": "chatgptDeviceCode", "loginId": "login-1", "authUrl": "https://auth.example.com/device",
				"verificationUrl": "https://auth.example.com/device", "userCode": "CODE-1"}
			notice = map[string]any{"jsonrpc": "2.0", "method": "account/login/completed", "params": map[string]any{"loginId": "login-1", "success": true}}
		case "account/logout":
			os.Remove(kept)
		case "plugin/list":
			result["marketplaces"] = []any{map[string]any{"name": "market-a", "plugins": []any{
				map[string]any{"name": "plugin-a", "installed": true, "enabled": true, "availability": "AVAILABLE"},
				map[string]any{"name": "plugin-b", "installed": true, "enabled": true, "availability": "DISABLED_BY_ADMIN"},
			}}}
		case "mcpServerStatus/list":
			result["data"] = []any{map[string]any{"name": "server-a", "tools": map[string]any{"one": map[string]any{}}, "authStatus": "unsupported"}}
		}
		send(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
		if notice != nil {
			send(notice)
		}
	}
	return 0
}

// pages shows the most recently opened page, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 110, H: 34}
	small = style.Size{W: 80, H: 24}
)

// open opens a view with an argument and mounts it in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen after any toasts that could cover it have closed.
func (w window) print() {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}
