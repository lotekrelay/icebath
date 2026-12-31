package models_test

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
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The two repositories of the hub: one that fits any computer, and one that fits none.
const (
	smallRepo = "vendor/small-GGUF"
	largeRepo = "vendor/large-GGUF"
	hubHost   = "huggingface.co"
)

// hub stands in for the model hub on loopback. The server reaches it as its proxy, and trusts its certificate through SSL_CERT_FILE. Every
// other host is refused, so nothing leaves this computer.
type hub struct {
	file []byte            // The model file of the small repository.
	env  map[string]string // What has a server reach the hub.

	mu   sync.Mutex
	hold chan struct{} // The second half of a download waits for this to close.
	sent int           // The bytes of the file that went out so far.
}

// newHub starts a hub.
func newHub(t *testing.T) *hub {
	t.Helper()
	h := &hub{file: append(header(), make([]byte, 4<<20)...), hold: make(chan struct{})}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test hub"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{hubHost}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, about, about, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "hub.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	secure := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"http/1.1"}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go h.tunnel(conn, secure)
		}
	}()
	h.env = map[string]string{"HTTPS_PROXY": "http://" + listener.Addr().String(), "https_proxy": "http://" + listener.Addr().String(), "SSL_CERT_FILE": file}
	return h
}

// through has the server of this test reach the hub. The server reads the proxy for each request, so it runs in Options.Prepare, after the
// harness pointed the proxy at nothing.
func (h *hub) through(t *testing.T) {
	for name, value := range h.env {
		t.Setenv(name, value)
	}
}

// one hands a single connection to an HTTP server.
type one struct {
	net.Conn
	given chan net.Conn
}

func (o *one) Accept() (net.Conn, error) {
	if conn, ok := <-o.given; ok {
		return conn, nil
	}
	return nil, net.ErrClosed
}
func (o *one) Close() error   { return nil }
func (o *one) Addr() net.Addr { return o.Conn.LocalAddr() }

func (h *hub) tunnel(conn net.Conn, secure *tls.Config) {
	request, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil || request.Method != http.MethodConnect || !strings.HasPrefix(request.Host, hubHost) {
		_, _ = conn.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"))
		conn.Close()
		return
	}
	_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
	given := make(chan net.Conn, 1)
	given <- tls.Server(conn, secure)
	server := &http.Server{Handler: h, ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			close(given)
		}
	}}
	_ = server.Serve(&one{conn, given})
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	say := func(value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
	sum := sha256.Sum256(h.file)
	digest := hex.EncodeToString(sum[:])
	entry := func(name, oid string, size int64) any {
		return []any{map[string]any{"type": "file", "path": name, "size": size, "lfs": map[string]any{"oid": oid, "size": size}}}
	}
	switch path := r.URL.Path; {
	case path == "/api/models":
		say([]any{map[string]any{"id": largeRepo, "downloads": 900, "likes": 9, "pipeline_tag": "text-generation"},
			map[string]any{"id": smallRepo, "downloads": 100, "likes": 1, "pipeline_tag": "text-generation"}})
	case path == "/api/models/"+smallRepo+"/tree/main":
		say(entry("small-Q4_K_M.gguf", digest, int64(len(h.file))))
	case path == "/api/models/"+largeRepo+"/tree/main":
		say(entry("large-Q4_K_M.gguf", strings.Repeat("ab", 32), 9<<40))
	case path == "/api/models/"+smallRepo, path == "/api/models/"+largeRepo:
		say(map[string]any{"sha": "1", "pipeline_tag": "text-generation", "cardData": map[string]any{"license": "mit"}})
	case strings.HasSuffix(path, ".gguf"):
		http.ServeContent(&slow{w, h, r}, r, "", time.Time{}, bytes.NewReader(h.file))
	default:
		http.NotFound(w, r)
	}
}

// release lets a download go on past its first half.
func (h *hub) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.hold)
}

// slow writes a file and stops halfway until the hub lets it go on.
type slow struct {
	http.ResponseWriter
	hub *hub
	to  *http.Request
}

func (s *slow) Write(p []byte) (int, error) {
	s.hub.mu.Lock()
	s.hub.sent += len(p)
	half := s.hub.sent > len(s.hub.file)/2
	s.hub.mu.Unlock()
	if half {
		s.ResponseWriter.(http.Flusher).Flush()
		select {
		case <-s.hub.hold:
		case <-s.to.Context().Done():
			return 0, s.to.Context().Err()
		}
	}
	return s.ResponseWriter.Write(p)
}

// header is the start of a small model file.
func header() []byte {
	var body, infos bytes.Buffer
	pairs, tensors := 0, 0
	text := func(w *bytes.Buffer, s string) {
		_ = binary.Write(w, binary.LittleEndian, uint64(len(s)))
		w.WriteString(s)
	}
	str := func(key, value string) {
		text(&body, key)
		_ = binary.Write(&body, binary.LittleEndian, uint32(8))
		text(&body, value)
		pairs++
	}
	num := func(key string, value uint32) {
		text(&body, key)
		_ = binary.Write(&body, binary.LittleEndian, uint32(4))
		_ = binary.Write(&body, binary.LittleEndian, value)
		pairs++
	}
	str("general.architecture", "llama")
	str("general.name", "Small Model")
	num("general.file_type", 15)
	num("llama.block_count", 2)
	num("llama.context_length", 8192)
	num("llama.embedding_length", 64)
	num("llama.attention.head_count", 4)
	num("llama.attention.head_count_kv", 2)
	str("tokenizer.ggml.model", "gpt2")
	text(&body, "tokenizer.ggml.tokens")
	_ = binary.Write(&body, binary.LittleEndian, uint32(9))
	_ = binary.Write(&body, binary.LittleEndian, uint32(8))
	_ = binary.Write(&body, binary.LittleEndian, uint64(3))
	for _, token := range []string{"a", "b", "c"} {
		text(&body, token)
	}
	pairs++
	str("tokenizer.chat_template", "{% for m in messages %}{{ m.content }}{% endfor %}")
	for _, name := range []string{"token_embd.weight", "blk.0.attn_q.weight", "blk.1.attn_q.weight"} {
		text(&infos, name)
		_ = binary.Write(&infos, binary.LittleEndian, uint32(2))
		_ = binary.Write(&infos, binary.LittleEndian, uint64(64))
		_ = binary.Write(&infos, binary.LittleEndian, uint64(64))
		_ = binary.Write(&infos, binary.LittleEndian, uint32(0))
		_ = binary.Write(&infos, binary.LittleEndian, uint64(tensors*16384))
		tensors++
	}
	var out bytes.Buffer
	out.WriteString("GGUF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(3))
	_ = binary.Write(&out, binary.LittleEndian, uint64(tensors))
	_ = binary.Write(&out, binary.LittleEndian, uint64(pairs))
	out.Write(body.Bytes())
	out.Write(infos.Bytes())
	return out.Bytes()
}
