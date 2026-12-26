package packages

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/lotekrelay/icebath/v2/internal/config"
)

// TestVerifyRepairStaysReadOnly verifies Verify(repair=true) removes corrupt uv cache entries without downloading uv or Python.
func TestVerifyRepairStaysReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(RuntimeDirEnv, filepath.Join(dir, "runtime"))
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	h := New(cfg)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	// Restrict spawned PATH so h.provided never inspects ambient system binaries.
	h.Spawning(func(*config.Config, map[string]string) map[string]string { return map[string]string{"PATH": ""} })

	distInfoDir := filepath.Join(h.uvCache(), "archive-v0", "bucket1", "demo_pkg-1.0.0.dist-info")
	if err := os.MkdirAll(distInfoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Empty WHEEL triggers corruptCached without requiring uv or Python to be installed.
	if err := os.WriteFile(filepath.Join(distInfoDir, "WHEEL"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := h.Verify(context.Background(), cfg, true)
	if err != nil {
		t.Fatalf("Verify(repair=true): %v", err)
	}
	if got.CacheError != "" {
		t.Fatalf("Verify CacheError = %q", got.CacheError)
	}
	if entries, err := os.ReadDir(h.store().root); err == nil && len(entries) != 0 {
		t.Fatalf("Verify(repair=true) created store entries: %v", entries)
	}
	if runtime.GOOS != "windows" {
		if !slices.Equal(got.Repaired, []string{"demo-pkg"}) || len(got.Corrupt) != 0 {
			t.Errorf("Verify repaired=%v corrupt=%v, want [demo-pkg] and []", got.Repaired, got.Corrupt)
		}
	}
}

// TestTheComputersOwnGitIsNotUnsupported verifies that git, which icebath runs from the computer itself everywhere but on Windows, is
// listed and verified as the computer's own program with where it is, and that a computer without one is told how to install it.
func TestTheComputersOwnGitIsNotUnsupported(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(RuntimeDirEnv, filepath.Join(dir, "runtime"))
	t.Setenv(config.ManagedDirEnv, filepath.Join(dir, "managed"))
	t.Setenv(config.ManagedSystemEnv, "")
	cfg := config.New(dir)
	t.Cleanup(func() { cfg.Close() })
	h := New(cfg)
	if err := cfg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.ProfileDir("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Use("default"); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(bin, "git")
	if err := os.WriteFile(own, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := bin
	h.Spawning(func(*config.Config, map[string]string) map[string]string { return map[string]string{"PATH": path} })
	git := func() Program {
		t.Helper()
		listed, err := h.List(cfg)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(listed, func(p Program) bool { return p.Name == Git })
		if i < 0 {
			t.Fatal("List does not list git")
		}
		return listed[i]
	}
	p, err := h.Package(Git)
	if err != nil {
		t.Fatal(err)
	}
	target := CurrentTarget()
	f, err := readFacts(h.store().root, false)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if got := git(); got.Standing == FromSystem || got.Standing == Unsupported {
			t.Errorf("git on Windows is %v, want the PortableGit icebath installs", got.Standing)
		}
		return
	}
	if got := git(); got.Standing != FromSystem || got.System != own || got.Unsupported != "" || got.Lacking != "" {
		t.Errorf("git = %+v, want the computer's own at %s", got, own)
	}
	if row := h.verifyOne(cfg, p, h.lock(), f, h.store(), target); row.Verdict != VerifiedSystem ||
		row.Detail != "icebath uses the git installed on this computer at "+own+"." {
		t.Errorf("verifying git = %+v, want the computer's own at %s", row, own)
	}
	path = ""
	if got := git(); got.Standing != FromSystem || got.System != "" || got.Lacking != p.lacking() {
		t.Errorf("git on a computer without one = %+v, want how to install it", got)
	}
	if row := h.verifyOne(cfg, p, h.lock(), f, h.store(), target); row.Verdict != VerifiedAbsent ||
		row.Detail != "This computer does not have git, and icebath does not install its own copy. "+p.lacking() {
		t.Errorf("verifying git on a computer without one = %+v, want it absent with how to install it", row)
	}
	if how, system := h.Lacking(Git); !system || how != p.lacking() {
		t.Errorf("Lacking(git) = %q, %v, want how to install the computer's own", how, system)
	}
}

// TestPackageFullNameAndAliasRouting verifies Windows package path classification and per-package alias path derivation.
func TestPackageFullNameAndAliasRouting(t *testing.T) {
	const full = "Contoso.SampleTool_1.2.3.0_x64__8wekyb3d8bbwe"
	env := map[string]string{
		"ProgramFiles": `C:\Program Files`,
		"ProgramW6432": `C:\Program Files`,
		"LOCALAPPDATA": `C:\Users\ada\AppData\Local`,
	}
	getenv := func(key string) string { return env[key] }
	exe := `C:\Program Files\WindowsApps\` + full + `\sample.exe`
	if got := PackageFullName(exe, getenv); got != full {
		t.Fatalf("PackageFullName(%q) = %q, want %q", exe, got, full)
	}
	wantAlias := `C:\Users\ada\AppData\Local\Microsoft\WindowsApps\Contoso.SampleTool_8wekyb3d8bbwe\sample.exe`
	if got := AppExecutionAlias("sample", full, getenv); got != wantAlias {
		t.Fatalf("AppExecutionAlias = %q, want %q", got, wantAlias)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("ProgramFiles", env["ProgramFiles"])
		t.Setenv("ProgramW6432", env["ProgramW6432"])
		t.Setenv("LOCALAPPDATA", env["LOCALAPPDATA"])
		checked := windowsApp(Candidate{Value: exe, Source: "explicit", Present: true}, getenv)
		if len(checked) != 2 || checked[0].Excluded == "" || checked[1].Value != wantAlias {
			t.Fatalf("windowsApp explicit candidate = %+v", checked)
		}
	}
}

// TestTreeDigestSkipsDirectoryLinksAndJunctions verifies treeDigest records directory links by target without descending into them.
func TestTreeDigestSkipsDirectoryLinksAndJunctions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "entry")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("stable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "payload.txt"), []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v (%s)", err, out)
		}
		// Self-pointing junction must not trigger infinite recursion during WalkDir.
		selfLink := filepath.Join(root, "cycle")
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", selfLink, root).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J cycle: %v (%s)", err, out)
		}
	} else {
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
	}
	// Sibling sorting past "linked" confirms WalkDir did not skip remaining siblings in root.
	if err := os.WriteFile(filepath.Join(root, "zzz.txt"), []byte("after-link"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := treeDigest(root)
	if err != nil {
		t.Fatalf("treeDigest first: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "payload.txt"), []byte("changed-outside-tree"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := treeDigest(root)
	if err != nil {
		t.Fatalf("treeDigest second: %v", err)
	}
	if first != second {
		t.Errorf("treeDigest descended into linked directory: %s != %s", first, second)
	}
}
