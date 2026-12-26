package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/install"
	"github.com/lotekrelay/icebath/v2/internal/server"
	"github.com/lotekrelay/icebath/v2/internal/server/servertest"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	installv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/install/v1"
)

// TestTheReportSaysAClientWithATicketOfThisComputerIsHere verifies that Report says here to a local ticketed client, not a password one.
func TestTheReportSaysAClientWithATicketOfThisComputerIsHere(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "local"))
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(filepath.Join(dir, "settings"))
	t.Cleanup(func() { cfg.Close() })
	ticketed := servertest.Ticketed(t, cfg)
	// servertest serves the settings folder with a server of its own, so the run the report names is a server of another folder.
	other := config.New(filepath.Join(dir, "other"))
	t.Cleanup(func() { other.Close() })
	host := server.New(other)
	t.Cleanup(func() { host.Close() })
	svc := &service{host: host, daemon: install.NewDaemon(cfg.Dir()), config: cfg}
	report, err := svc.Report(context.Background(), &installv1.ReportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if report.GetHere() {
		t.Error("Report to a password client says it runs on the server's computer")
	}
	// The check runs on the test server's request goroutine, so it reports with Errorf, never Fatal.
	ticketed("default", server.PurposeNativeHTTP, server.ScopeProfile, func(ctx context.Context) {
		report, err := svc.Report(ctx, &installv1.ReportRequest{})
		switch {
		case err != nil:
			t.Errorf("Report to a local program with a ticket = %v", err)
		case !report.GetHere():
			t.Error("Report to a local program with a ticket from the control channel says it runs on another computer")
		}
	})
}

// TestAProgramHostingTheFolderServesIt verifies that the report of a program that hosts the settings folder with its embedded server
// says that it serves the folder, observes the folder hosted by this very process, and leaves out the sentence that names the hosting
// program to the program itself.
func TestAProgramHostingTheFolderServesIt(t *testing.T) {
	// The folder's control socket needs a short path.
	root, err := os.MkdirTemp("", "ib")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	for name, folder := range map[string]string{"HOME": "home", "USERPROFILE": "home", "XDG_CONFIG_HOME": "home/config",
		"XDG_CACHE_HOME": "home/cache", "XDG_DATA_HOME": "home/data", "XDG_STATE_HOME": "home/state", "AppData": "home/appdata",
		"LocalAppData": "home/localappdata", config.HomeVariable: "s", config.ManagedDirEnv: "managed"} {
		t.Setenv(name, filepath.Join(root, filepath.FromSlash(folder)))
	}
	t.Setenv(config.ManagedSystemEnv, "")
	dir := filepath.Join(root, "s")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The control channel reports the folder's resolved path.
	dir = fsx.Resolved(dir)
	cfg := config.New(dir)
	t.Cleanup(func() { cfg.Close() })
	host := server.New(cfg)
	t.Cleanup(func() { host.Close() })
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.ProfileDir("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	hosted, err := host.Host(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hosted.Close)
	svc := &service{host: host, daemon: install.NewDaemon(cfg.Dir()), config: cfg}
	report, err := svc.Report(t.Context(), &installv1.ReportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	observed := report.GetObserved()
	if !report.GetServing() || observed.GetState() != "hosted" || observed.GetPid() != int64(os.Getpid()) {
		t.Fatalf("Report of the hosting program says serving %v and observes %v, want it serving and hosting the folder itself",
			report.GetServing(), observed)
	}
	if observed.GetDetail() != "" {
		t.Errorf("Report of the hosting program tells it %q, want no sentence that names itself as another program", observed.GetDetail())
	}
}
