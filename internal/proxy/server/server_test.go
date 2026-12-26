package server

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/credentials"
	"github.com/lotekrelay/icebath/v2/internal/provider"
	"github.com/lotekrelay/icebath/v2/internal/proxy"
	proxyconfig "github.com/lotekrelay/icebath/v2/internal/proxy/config"
	"github.com/lotekrelay/icebath/v2/internal/server"
	proxyv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/proxy/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
)

// TestSharingTheSignInIsGuarded verifies that turning the sign-in proxy on and choosing its upstream need the capability writing its
// settings needs, and that reading it and turning it off do not.
func TestSharingTheSignInIsGuarded(t *testing.T) {
	want := map[string]string{
		proxyv1connect.SignInProxyServiceStartProcedure:  server.CanLower,
		proxyv1connect.SignInProxyServiceChooseProcedure: server.CanLower,
	}
	if got := (&service{}).Guards(); !maps.Equal(got, want) {
		t.Fatalf("Guards() = %v, want %v", got, want)
	}
}

// TestTheStatusTellsWhatToDoInAnyClient verifies that the lines SignInProxyService.Status answers with say what starts the proxy and
// where to sign in to an upstream in words that hold in any client, each upstream in its own sentence, while /signin-proxy gives its
// slash commands and lists the upstreams.
func TestTheStatusTellsWhatToDoInAnyClient(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	px := proxy.New(cfg, &provider.Registry{}, &credentials.Registry{}, nil)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.ProfileDir("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.Close() })
	verbs := &Verbs{proxy: px}
	plain := strings.Join(verbs.Status(cfg.In("default"), false).GetLines(), "\n")
	if !strings.Contains(plain, "The sign-in proxy is off. Start it to let apps use your provider sign-in.") ||
		strings.Contains(plain, "/"+proxyconfig.Name) {
		t.Errorf("Status lines = %q, want how to start it without a slash command", plain)
	}
	if slashed := strings.Join(verbs.Lines(cfg.In("default"), false, Slashed), "\n"); !strings.Contains(slashed,
		"Start it with /"+proxyconfig.Name+" start.") {
		t.Errorf("/%s status = %q, want its start command", proxyconfig.Name, slashed)
	}
	offer := proxy.Offer{Upstream: proxy.Upstream{Name: "acme", Title: "Acme"}, Label: "Acme Cloud"}
	if got, want := Plain.offer(offer, true), "Acme (acme) needs a sign-in. Sign in to Acme Cloud in this profile's providers. The proxy "+
		"forwards with it."; got != want {
		t.Errorf("the plain line of an upstream without a sign-in = %q, want %q", got, want)
	}
	if got, want := Slashed.offer(offer, true), "- acme: Acme, needs a sign-in to Acme Cloud in /providers (in use)"; got != want {
		t.Errorf("the /%s line of an upstream without a sign-in = %q, want %q", proxyconfig.Name, got, want)
	}
	if got := remedy(offer); got != "Sign in to Acme Cloud in this profile's providers." {
		t.Errorf("Offer.remedy = %q, want the sign-in in words that hold in any client", got)
	}
}

// TestStartingNeedsTheTermsConfirmed verifies that SignInProxyService.Start refuses to turn the proxy on before the user confirmed the
// provider terms, and leaves it off.
func TestStartingNeedsTheTermsConfirmed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	proxyconfig.Register(cfg, func() []config.Option { return nil })
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	// Start resolves the profile before it reads whether the proxy is on, so the profile has to exist, as it does on a real server.
	if err := os.MkdirAll(cfg.ProfileDir("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cfg.Close() })
	s := &service{config: cfg}
	_, err := s.Start(context.Background(), &proxyv1.StartRequest{Profile: "default"})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), proxyconfig.Notice) {
		t.Fatalf("Start(not consented) = %v, want the terms to confirm", err)
	}
	if cfg.In("default").GetBool(proxyconfig.Enabled) {
		t.Fatal("a refused Start turned the sign-in proxy on")
	}
	if got := BaseURL("127.0.0.1:8653"); got != "http://127.0.0.1:8653/v1" {
		t.Errorf("BaseURL() = %q", got)
	}
}
