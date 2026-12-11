package antigravity

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness"
)

func fakeAgy(t *testing.T, plugins string) func() []string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	write(t, filepath.Join(bin, "plugins.json"), plugins)
	write(t, filepath.Join(bin, "agy"), "#!/bin/sh\necho \"$*\" >> '"+log+"'\n[ \"$1 $2\" != 'plugin list' ] || cat '"+bin+"/plugins.json'\n")
	must(t, os.Chmod(filepath.Join(bin, "agy"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() []string {
		data, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
}

func TestSetupInstallsTheMagiPluginOfTheReleaseItRuns(t *testing.T) {
	const release = "https://github.com/felitrejos/magi/tree/v2.2.0/plugin"
	for _, c := range []struct {
		name, plugins, version, did string
		then                        []string
	}{
		{"missing", `[{"name":"firebase","enabled":true,"version":"9.0.0"}]`, "2.2.0", "Installed", []string{"plugin install " + release}},
		{"older", `[{"name":"magi","enabled":true,"version":"2.1.0"}]`, "2.2.0", "Updated", []string{"plugin install " + release}},
		{"turned off", `[{"name":"magi","enabled":false,"version":"2.2.0"}]`, "2.2.0", "Turned on", []string{"plugin enable magi"}},
		{"older and turned off", `[{"name":"magi","enabled":false,"version":"2.1.0"}]`, "2.2.0", "Updated and turned on", []string{"plugin install " + release, "plugin enable magi"}},
		{"current", `[{"name":"magi","enabled":true,"version":"2.2.0"}]`, "2.2.0", "", nil},
		{"missing under a dev build", `[]`, "dev", "Installed", []string{"plugin install https://github.com/felitrejos/magi/tree/main/plugin"}},
		{"installed under a dev build", `[{"name":"magi","enabled":true,"version":"2.2.0"}]`, "dev", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := fakeAgy(t, c.plugins)
			m := local(t)
			note, err := H.Install(m, c.version)
			must(t, err)
			want := ""
			if c.did != "" {
				want = c.did + " the magi plugin in Antigravity on " + m.Name() + ".\n"
			}
			if got := calls(); note != want || strings.Join(got, "\n") != strings.Join(append([]string{"plugin list --json"}, c.then...), "\n") {
				t.Errorf("Install said %q and ran agy %q, want %q after listing plugins, and %q", note, got, c.then, want)
			}
		})
	}
	calls := fakeAgy(t, `[{"name":"magi","enabled":true,"version":"2.2.0"}]`)
	if note, err := H.Uninstall(local(t)); err != nil || note == "" || !slices.Contains(calls(), "plugin uninstall magi") {
		t.Errorf("Uninstall said %q, %v and ran agy %q, want it to uninstall magi's plugin", note, err, calls())
	}
	calls = fakeAgy(t, `[]`)
	if note, err := H.Uninstall(local(t)); err != nil || note != "" || len(calls()) != 1 {
		t.Errorf("without the plugin, Uninstall said %q, %v and ran agy %q, want nothing to do", note, err, calls())
	}
}

func TestCheckRunsTheMagiThePluginRuns(t *testing.T) {
	plugin := t.TempDir()
	write(t, filepath.Join(plugin, "bin", "magi"), "#!/bin/sh\n[ \"$1\" = version ] && echo 'magi 2.2.0'\n")
	must(t, os.Chmod(filepath.Join(plugin, "bin", "magi"), 0o755))
	fakeAgy(t, `[{"name":"magi","enabled":false,"version":"2.2.0","path":"`+plugin+`"}]`)
	const off = "magi 2.2.0 through its plugin, which is turned off there, so Antigravity sessions don't get its tools until the user turns it on"
	if runs, err := H.Check(local(t)); err != nil || runs != off {
		t.Errorf("with the plugin turned off, Check said %q, %v, want %q", runs, err, off)
	}
	fakeAgy(t, `[]`)
	if runs, err := H.Check(local(t)); err == nil || !strings.Contains(err.Error(), "setup_machine") {
		t.Errorf("without the plugin, Check said %q, %v, want an error that says to set the machine up again", runs, err)
	}
}

func TestTheCallerIsTheConversationTheUserSees(t *testing.T) {
	dir := home(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	hold(t, cwd, filepath.Join(dir, "presence", idle+".lock"))
	summaries(t, dir, `('`+idle+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', '', '2026-12-11 11:48:00+00:00')`)
	sqlite(t, filepath.Join(dir, "conversations", idle+".db"), "create table steps (idx integer, status integer); insert into steps values (0, 3);")
	const root = "antigravity.google/root_conversation_id"
	call := harness.Call{Meta: map[string]any{"antigravity.google/conversation_id": busy, root: idle}}
	s, err := H.Caller(local(t), call)
	if err != nil || s.ID != idle {
		t.Errorf("a subagent's call came from %+v, %v, want the conversation it runs under, %s", s, err, idle)
	}
	if folder, err := H.Folder(local(t), call); err != nil || folder != cwd {
		t.Errorf("the call's folder is %q, %v, want its conversation's, %s", folder, err, cwd)
	}
	for _, meta := range []map[string]any{{}, {root: closed}} {
		if s, err := H.Caller(local(t), harness.Call{Meta: meta}); !errors.Is(err, harness.ErrNoSession) {
			t.Errorf("a call with _meta %v came from %+v, %v, want no session", meta, s, err)
		}
	}
}
