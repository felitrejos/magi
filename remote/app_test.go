//go:build darwin

package main

import (
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func init() {
	appPath = "/nonexistent/magi.app"
}

func fakeApp(t *testing.T, dir, id, version string) string {
	t.Helper()
	app := filepath.Join(dir, "magi.app")
	must(t, os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755))
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleExecutable</key><string>magi</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
</dict></plist>
`
	must(t, os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644))
	exe, err := os.ReadFile("/usr/bin/true")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(app, "Contents", "MacOS", "magi"), exe, 0o755))
	run(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
	return app
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

func withVersion(t *testing.T, v string) {
	was := version
	version = v
	t.Cleanup(func() { version = was })
}

func withApp(t *testing.T) string {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("MAGI_RELEASE_URL", "file://"+t.TempDir())
	dir := t.TempDir()
	was := appPath
	appPath = filepath.Join(dir, "magi.app")
	t.Cleanup(func() { appPath = was })
	return dir
}

func TestOnlyMagisSignedAppAtMagisVersionUnpacks(t *testing.T) {
	withVersion(t, "1.0.0")
	for _, tc := range []struct {
		name, refusal string
		fill          func(t *testing.T, dir string)
	}{
		{"ad-hoc signed", "isn't signed by magi's certificate", func(t *testing.T, dir string) {
			fakeApp(t, dir, appBundleID, "1.0.0")
		}},
		{"an older version", `is version "0.9.0", not 1.0.0`, func(t *testing.T, dir string) {
			fakeApp(t, dir, appBundleID, "0.9.0")
		}},
		{"a symlink", "holds no magi.app folder", func(t *testing.T, dir string) {
			must(t, os.Symlink(fakeApp(t, filepath.Join(dir, "elsewhere"), appBundleID, "1.0.0"), filepath.Join(dir, "magi.app")))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			build := filepath.Join(dir, "build")
			tc.fill(t, build)
			image := filepath.Join(dir, "magi.dmg")
			run(t, "/usr/bin/hdiutil", "create", "-quiet", "-srcfolder", build, "-format", "UDZO", image)
			if _, err := unpackApp(image, dir); err == nil || !strings.Contains(err.Error(), tc.refusal) {
				t.Fatalf("unpackApp = %v, want %q", err, tc.refusal)
			}
		})
	}
}

func TestTheAppIsReplacedInPlace(t *testing.T) {
	dir := t.TempDir()
	for i, dest := range []string{fakeApp(t, filepath.Join(dir, "installed"), appBundleID, "1.0.0"), filepath.Join(dir, "magi.app")} {
		must(t, replaceApp(fakeApp(t, filepath.Join(dir, "staged", strconv.Itoa(i)), appBundleID, "2.0.0"), dest))
		if got, err := appInfo(dest, "CFBundleShortVersionString"); err != nil || got != "2.0.0" {
			t.Fatalf("after replacing, %s is %q, %v; want 2.0.0", dest, got, err)
		}
	}
}

func TestSetupRefusesAnAppItCantReplace(t *testing.T) {
	withVersion(t, "1.0.0")
	dir := withApp(t)
	must(t, os.Rename(fakeApp(t, filepath.Join(dir, "other"), "com.example.other", "1.0.0"), filepath.Join(dir, "Magi.app")))
	if err := setUpApp(io.Discard); err == nil || !strings.Contains(err.Error(), "isn't magi's menu bar app") {
		t.Fatalf("setUpApp = %v, want another app refused", err)
	}
	if updateApp(log.New(io.Discard, "", 0)) {
		t.Fatal("the watcher won't try again after a refused update")
	}
}

func TestTheWatcherUpdatesOnlyAStaleApp(t *testing.T) {
	for _, tc := range []struct {
		name, magi, app string
		updatesItself   bool
		tried           bool
	}{
		{"current", "1.0.0", "1.0.0", false, false},
		{"absent", "1.0.0", "", false, false},
		{"dev", "dev", "0.9.0", false, false},
		{"older", "1.0.0", "0.9.0", false, true},
		{"older, but updates itself", "1.0.0", "0.9.0", true, false},
		{"newer", "0.9.0", "1.0.0", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withVersion(t, tc.magi)
			dir := withApp(t)
			if tc.app != "" {
				fakeApp(t, dir, appBundleID, tc.app)
			}
			if tc.updatesItself {
				run(t, "/usr/bin/plutil", "-insert", "SUFeedURL", "-string", "https://example.com", filepath.Join(appPath, "Contents", "Info.plist"))
			}
			var logged strings.Builder
			if current := updateApp(log.New(&logged, "", 0)); current == tc.tried || strings.Contains(logged.String(), "failed") != tc.tried {
				t.Fatalf("updateApp = %v, logged %q", current, logged.String())
			}
		})
	}
}
