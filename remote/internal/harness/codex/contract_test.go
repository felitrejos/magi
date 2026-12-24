//go:build contract

package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func contractHome(t *testing.T) (*sh.Local, string) {
	t.Helper()
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal("codex isn't installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", filepath.Join(dir, ".codex"))
	must(t, os.Mkdir(filepath.Join(dir, ".codex"), 0o755))
	return local(t), dir
}

var prompted = regexp.MustCompile(`"type":"(user_message|UserMessage)"`)

// The model server is a closed local port, so the turn never reaches OpenAI and holds the thread.
func execThread(t *testing.T, dir, work string) (id, rollout string, turn *exec.Cmd) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	turn = exec.CommandContext(ctx, "codex", "exec", "--skip-git-repo-check",
		"-c", "analytics.enabled=false",
		"-c", `model_providers.nowhere={name="nowhere",base_url="http://127.0.0.1:9/v1",wire_api="responses",request_max_retries=0,stream_max_retries=0}`,
		"-c", "model_provider=nowhere", "-c", "model=none", "Round the cart total")
	turn.Dir = work
	turn.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, turn.Start())
	t.Cleanup(func() { syscall.Kill(-turn.Process.Pid, syscall.SIGKILL); turn.Wait() })
	for ctx.Err() == nil {
		rollouts, _ := filepath.Glob(filepath.Join(dir, ".codex", "sessions", "*", "*", "*", "rollout-*.jsonl"))
		if len(rollouts) == 1 {
			rollout = rollouts[0]
			id = strings.TrimSuffix(filepath.Base(rollout), ".jsonl")
			id = id[len(id)-36:]
			_, held := os.Stat(filepath.Join(dir, ".codex", "thread-writer-locks", id+".lock"))
			written, _ := os.ReadFile(rollout)
			if held == nil && prompted.Match(written) {
				return id, rollout, turn
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("codex exec never held a thread with its prompt written")
	return
}

func TestContractCodexThreadIsFoundWhileCodexHoldsItAndArchivedOnceItLetsGo(t *testing.T) {
	m, dir := contractHome(t)
	work := filepath.Join(dir, "shop")
	must(t, os.Mkdir(work, 0o755))
	if path, err := recordedPath(m, "01a24d85-2721-7c92-886e-359cffbaab02"); err != nil || path != "" {
		t.Errorf("Codex's record of a thread it never saw = %q, %v", path, err)
	}
	id, rollout, turn := execThread(t, dir, work)
	f, err := H.Find(m, id)
	if err != nil || f.History != rollout || f.Cwd != work || f.Live == nil || f.Live.Status != "busy" {
		t.Fatalf("Find while codex exec runs the thread = %+v (live %+v), %v", f, f.Live, err)
	}
	if turns, err := H.Turns(m, rollout); err != nil || turns != 1 {
		t.Errorf("Turns of a thread given one prompt = %d, %v", turns, err)
	}
	if refusal, err := H.Refusal(m, f); err != nil || refusal != "it isn't a terminal Codex session" {
		t.Errorf("Refusal of a codex exec thread = %q, %v", refusal, err)
	}
	if err := H.Retire(m, f, "server"); err == nil {
		t.Error("Codex archived a thread codex exec holds")
	}
	if _, err := os.Stat(rollout); err != nil {
		t.Errorf("the held thread's rollout moved: %v", err)
	}

	syscall.Kill(-turn.Process.Pid, syscall.SIGINT)
	turn.Wait()
	if running, err := H.RunningThere(m, id); err != nil || running {
		t.Errorf("RunningThere once codex exec ended = %v, %v", running, err)
	}
	if err := H.Retire(m, f, "server"); err != nil {
		t.Fatalf("Retire = %v", err)
	}
	archived := H.RetiredAs(f, "server")
	if path, err := recordedPath(m, id); err != nil || path != archived {
		t.Errorf("Codex records the archived thread at %q, %v; want %q", path, err, archived)
	}
	if err := H.Unretire(m, f, "server"); err != nil {
		t.Fatalf("Unretire = %v", err)
	}
	if _, err := os.Stat(rollout); err != nil {
		t.Errorf("the thread wasn't unarchived to its rollout: %v", err)
	}
	if err := H.CarryName(m, harness.Found{ID: id, Name: `Round the "cart" total`}); err != nil {
		t.Fatalf("CarryName = %v", err)
	}
	if f, err := H.Find(m, id); err != nil || f.Name != `Round the "cart" total` {
		t.Errorf("Find after CarryName = %+v, %v", f, err)
	}
}

func TestContractCodexTrustsTheMovedCheckoutsRoot(t *testing.T) {
	m, dir := contractHome(t)
	from, to := filepath.Join(dir, "shop"), filepath.Join(dir, "moved", "shop")
	for _, root := range []string{from, to} {
		must(t, os.MkdirAll(filepath.Join(root, "web"), 0o755))
		if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v: %s", err, out)
		}
	}
	write(t, filepath.Join(dir, ".codex", "config.toml"), "[projects."+`"`+from+`"`+"]\ntrust_level = \"trusted\"\n")
	if err := H.Trust(m, filepath.Join(to, "web")); err != nil {
		t.Fatalf("Trust = %v", err)
	}
	config, _ := os.ReadFile(filepath.Join(dir, ".codex", "config.toml"))
	if !strings.Contains(string(config), `[projects."`+to+`"]`) {
		t.Errorf("Codex's config doesn't trust the moved checkout's root:\n%s", config)
	}
	if trusted, err := H.Trusted(m, filepath.Join(to, "web")); err != nil || !trusted {
		t.Errorf("Trusted in the moved checkout = %v, %v", trusted, err)
	}
	write(t, filepath.Join(dir, ".codex", "config.toml"), string(config)+"\n[projects."+`"`+filepath.Join(to, "web")+`"`+"]\ntrust_level = \"untrusted\"\n")
	if trusted, err := H.Trusted(m, filepath.Join(to, "web")); err != nil || trusted {
		t.Errorf("Trusted in a folder Codex distrusts in a trusted checkout = %v, %v", trusted, err)
	}
}

func TestContractCodexReportsNoDaemonWhereNoneRuns(t *testing.T) {
	m, _ := contractHome(t)
	if versions, err := H.ServerVersions(m); err != nil || versions != nil {
		t.Errorf("ServerVersions with no daemon = %q, %v", versions, err)
	}
}

func TestContractCodexLoadsMagisPluginWithItsSkillAndNoHooks(t *testing.T) {
	m, dir := contractHome(t)
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	must(t, err)
	if out, err := exec.Command("codex", "plugin", "marketplace", "add", repo).CombinedOutput(); err != nil {
		t.Fatalf("adding this checkout as Codex's magi marketplace: %v\n%s", err, out)
	}
	if _, err := H.Install(m, "dev"); err != nil {
		t.Fatal(err)
	}
	var skills, hooks struct {
		Data []struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"skills"`
			Hooks  []json.RawMessage `json:"hooks"`
			Errors []json.RawMessage `json:"errors"`
		} `json:"data"`
	}
	if err := withAppServer(m, func(rpc *appServer) error {
		if err := rpc.call("skills/list", map[string]any{"cwds": []string{dir}, "forceReload": true}, &skills); err != nil {
			return err
		}
		return rpc.call("hooks/list", map[string]any{"cwds": []string{dir}}, &hooks)
	}); err != nil {
		t.Fatal(err)
	}
	if len(hooks.Data) != 1 || len(hooks.Data[0].Hooks) > 0 || len(hooks.Data[0].Errors) > 0 {
		t.Errorf("hooks/list = %+v; Codex must not run the Claude Code plugin's hooks", hooks)
	}
	if len(skills.Data) != 1 || len(skills.Data[0].Errors) > 0 {
		t.Fatalf("skills/list = %+v", skills)
	}
	for _, s := range skills.Data[0].Skills {
		if s.Name == "magi:handoff" && strings.HasPrefix(s.Description, "Move this running session to another machine") {
			return
		}
	}
	t.Errorf("Codex doesn't list magi's handoff skill: %+v", skills.Data[0].Skills)
}
