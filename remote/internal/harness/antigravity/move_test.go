package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
)

func summaries(t *testing.T, dir, rows string) {
	t.Helper()
	sqlite(t, filepath.Join(dir, "conversation_summaries.db"), `
		create table conversation_summaries (conversation_id text primary key, status text, last_modified_time datetime, workspace_uris text not null default '', title text not null default '', last_user_input_time datetime);
		insert into conversation_summaries values `+rows+`;`)
}

func TestStoppingAConversationQuitsOnlyAnIdleAgy(t *testing.T) {
	dir := home(t)
	hold(t, t.TempDir(), filepath.Join(dir, "presence", busy+".lock"))
	hold(t, t.TempDir(), filepath.Join(dir, "presence", idle+".lock"))
	summaries(t, dir, `('`+busy+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:46:45+00:00', '', '', '2026-12-11 11:46:45+00:00'),
		('`+idle+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', '', '2026-12-11 11:48:00+00:00')`)
	for _, id := range []string{busy, idle} {
		sqlite(t, filepath.Join(dir, "conversations", id+".db"), "create table steps (idx integer, status integer);")
	}
	m := local(t)
	sessions, err := H.Live(m)
	must(t, err)
	listed := map[string]harness.Session{}
	for _, s := range sessions {
		listed[s.ID] = s
	}

	if running, err := H.RunningThere(m, idle); err != nil || !running {
		t.Errorf("RunningThere for the open conversation gave %v, %v", running, err)
	}
	if running, err := H.RunningThere(m, closed); err != nil || running {
		t.Errorf("RunningThere for a closed conversation gave %v, %v", running, err)
	}
	if stopped, err := H.StopIfIdle(m, listed[busy]); !errors.Is(err, harness.ErrBusy) || stopped {
		t.Errorf("stopping the busy conversation gave %v, %v, want ErrBusy", stopped, err)
	}
	if syscall.Kill(listed[busy].PID, 0) != nil {
		t.Error("stopping the busy conversation quit its agy")
	}
	reused := listed[idle]
	reused.Started = "Mon Jan  1 00:00:00 2001"
	if stopped, err := H.StopIfIdle(m, reused); err == nil || stopped || syscall.Kill(reused.PID, 0) != nil {
		t.Errorf("stopping a pid that's now another process, while another agy has the conversation open, gave %v, %v, want it refused and left running", stopped, err)
	}
	if stopped, err := H.StopIfIdle(m, listed[idle]); err != nil || !stopped {
		t.Errorf("stopping the idle conversation gave %v, %v", stopped, err)
	}
	if running, err := H.RunningThere(m, idle); err != nil || running {
		t.Errorf("after the stop, RunningThere gave %v, %v", running, err)
	}
}

func TestTurnsLeavesOutMagisHandoffPrompt(t *testing.T) {
	home(t)
	db := filepath.Join(t.TempDir(), idle+".db")
	sqlite(t, db, `create table steps (idx integer, step_type integer, status integer, step_payload blob);
		insert into steps values
			(0, 14, 3, cast('fix the login page' as blob)),
			(1, 15, 3, cast('done' as blob)),
			(2, 14, 3, cast('`+harness.HandoffMarker+` from mac' as blob)),
			(3, 14, 3, cast('and the signup page' as blob));`)
	m := local(t)

	if n, err := H.Turns(m, db); err != nil || n != 2 {
		t.Errorf("Turns gave %d, %v, want the user's 2", n, err)
	}
	if n, err := H.Turns(m, db+".gone"); err != nil || n != 0 {
		t.Errorf("Turns of a missing conversation gave %d, %v", n, err)
	}
}

func TestAMovedConversationIsTrustedInExactlyItsFolder(t *testing.T) {
	home(t)
	m := local(t)
	dir := t.TempDir()
	if trusted, err := H.Trusted(m, dir); err != nil || trusted {
		t.Errorf("before agy has settings, Trusted gave %v, %v", trusted, err)
	}
	must(t, H.Trust(m, "/first"))
	if trusted, err := H.Trusted(m, "/first"); err != nil || !trusted {
		t.Errorf("trusting a folder before agy has settings gave %v, %v", trusted, err)
	}
	settings := filepath.Join(os.Getenv("HOME"), cliDir, "settings.json")
	write(t, settings, `{"theme": "dark", "trustedWorkspaces": ["/elsewhere"]}`)

	must(t, H.Trust(m, dir))
	for folder, want := range map[string]bool{dir: true, "/elsewhere": true, filepath.Join(dir, "sub"): false, filepath.Dir(dir): false} {
		if trusted, err := H.Trusted(m, folder); err != nil || trusted != want {
			t.Errorf("Trusted(%s) gave %v, %v, want %v", folder, trusted, err, want)
		}
	}
	var kept struct{ Theme string }
	if body, err := os.ReadFile(settings); err != nil || json.Unmarshal(body, &kept) != nil || kept.Theme != "dark" {
		t.Errorf("Trust left %s as %s, %v, want agy's other settings kept", settings, body, err)
	}
}

func TestOnlyAConversationAgyHasOpenCanMove(t *testing.T) {
	cli := home(t)
	app := filepath.Join(filepath.Dir(cli), "antigravity")
	hold(t, t.TempDir(), filepath.Join(cli, "presence", idle+".lock"))
	hold(t, t.TempDir(), filepath.Join(app, "presence", busy+".lock"))
	summaries(t, cli, `('`+idle+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', '', '2026-12-11 11:48:00+00:00')`)
	summaries(t, app, `('`+busy+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', '', '2026-12-11 11:48:00+00:00')`)
	for _, db := range []string{filepath.Join(cli, "conversations", idle+".db"), filepath.Join(cli, "conversations", closed+".db"), filepath.Join(app, "conversations", busy+".db")} {
		sqlite(t, db, "create table steps (idx integer, status integer);")
	}
	m := local(t)

	for id, movable := range map[string]bool{idle: true, busy: false, closed: false} {
		f, err := H.Find(m, id)
		must(t, err)
		if reason, err := H.Refusal(m, f); err != nil || (reason == "") != movable {
			t.Errorf("Refusal for %s gave %q, %v, want movable %v", id, reason, err, movable)
		}
	}
}

func TestWaitStartedWaitsForTheResumedConversationsFirstPrompt(t *testing.T) {
	dir := home(t)
	since := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	hold(t, t.TempDir(), filepath.Join(dir, "presence", idle+".lock"))
	summaries(t, dir, `('`+idle+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', '', '2026-12-11 11:59:59+00:00'),
		('`+busy+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 12:00:01+00:00', '', '', '2026-12-11 12:00:01.5+00:00')`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := H.WaitStarted(local(t).With(ctx), idle, since); err == nil {
		t.Error("a conversation whose last prompt came before the resume counted as started")
	}
	hold(t, t.TempDir(), filepath.Join(dir, "presence", busy+".lock"))
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if link, err := H.WaitStarted(local(t).With(ctx), busy, since); err != nil || link != "" {
		t.Errorf("WaitStarted gave %q, %v", link, err)
	}
}
