package tools

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	browserconfig "github.com/lotekrelay/icebath/v2/internal/browser/config"
	"github.com/lotekrelay/icebath/v2/internal/config"
	camofoxconfig "github.com/lotekrelay/icebath/v2/internal/plugins/defaults/tools/camofox/config"
)

// TestTheAddressIsSaidAsWritten verifies that ${VAR} URL placeholders are expanded for requests
// and preserved in error messages.
func TestTheAddressIsSaidAsWritten(t *testing.T) {
	t.Setenv(camofoxconfig.URLEnv, "")
	cfg := config.New(t.TempDir())
	cfg.Register(config.Sections{{Key: browserconfig.Key, Title: "Browser"}})
	camofoxconfig.Register(cfg)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.Close() })
	gone, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := gone.Addr().String()
	gone.Close()
	t.Setenv("ICEBATH_TEST_CAMOFOX", "http://"+at)
	if err := cfg.Set(camofoxconfig.URL, "${ICEBATH_TEST_CAMOFOX}/"); err != nil {
		t.Fatal(err)
	}
	s := &scope{ctx: context.Background(), cfg: cfg}
	if s.url() != "http://"+at || s.shownURL() != "${ICEBATH_TEST_CAMOFOX}" {
		t.Fatalf("url() = %q, shownURL() = %q", s.url(), s.shownURL())
	}
	_, err = s.send(http.MethodGet, s.url()+"/health", nil, nil, nil, 2, true)
	if err == nil || !strings.Contains(err.Error(), "${ICEBATH_TEST_CAMOFOX}/health") || strings.Contains(err.Error(), at) {
		t.Fatalf("send() error = %v, want ${ICEBATH_TEST_CAMOFOX}/health without expanded host %s", err, at)
	}
	if err := (&Camofox{}).Setup(cfg, "${ICEBATH_TEST_CAMOFOX}", ""); err != nil {
		t.Fatalf("Setup() with a set reference = %v, want it saved", err)
	}
	if written := cfg.Written(camofoxconfig.URL); written != "${ICEBATH_TEST_CAMOFOX}" {
		t.Fatalf("Setup() saved %v, want the reference as written", written)
	}
}

// TestAWrongAddressIsToldWhatToEnter verifies that invalid Camofox URLs return clear guidance with a valid example address.
func TestAWrongAddressIsToldWhatToEnter(t *testing.T) {
	cases := map[string]string{
		"not a url":      `Camofox URL "not a url" is not a web address. Enter an address such as http://localhost:9377.`,
		"localhost:9377": `Camofox URL "localhost:9377" has no scheme. Start it with http:// or https://, for example http://localhost:9377.`,
		"127.0.0.1:9377": `Camofox URL "127.0.0.1:9377" has no scheme. Start it with http:// or https://, for example http://127.0.0.1:9377.`,
		"camofox.lan":    `Camofox URL "camofox.lan" has no scheme. Start it with http:// or https://, for example http://camofox.lan.`,
		"ftp://camofox":  `Camofox URL "ftp://camofox" starts with ftp://. Start it with http:// or https:// instead.`,
		"http://":        `Camofox URL "http://" has no host. Enter an address such as http://localhost:9377.`,
		"/camofox":       `Camofox URL "/camofox" is not a web address. Enter an address such as http://localhost:9377.`,
	}
	for raw, want := range cases {
		if _, err := prepare(raw); err == nil || err.Error() != want {
			t.Errorf("prepare(%q) = %v, want %q", raw, err, want)
		}
	}
	for _, raw := range []string{"http://localhost:9377", "https://camofox.lan/base"} {
		if _, err := prepare(raw); err != nil {
			t.Errorf("prepare(%q) = %v, want it taken", raw, err)
		}
	}
}
