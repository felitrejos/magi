package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

func readLive(t *testing.T, name string) liveMachine {
	t.Helper()
	path, err := livePath(name)
	must(t, err)
	data, _ := os.ReadFile(path)
	var live liveMachine
	json.Unmarshal(data, &live)
	return live
}

const burn = `i=0; while [ "$i" -lt 300000 ]; do i=$((i + 1)); done`

func (f *fixture) worker(script string) int {
	f.t.Helper()
	done := filepath.Join(f.t.TempDir(), "done")
	cmd := exec.Command("sh", "-c", script, "sh", done)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(f.t, cmd.Start())
	f.t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	if !waitForFile(f.t, done, 30*time.Second) {
		f.t.Fatal("the worker never finished its work")
	}
	return cmd.Process.Pid
}

func usedBy(t *testing.T, stats string, pid int) (seconds float64, memoryMB int) {
	t.Helper()
	for _, field := range strings.Fields(stats) {
		if _, err := fmt.Sscanf(field, fmt.Sprintf("%d:%%g:%%d", pid), &seconds, &memoryMB); err == nil {
			return seconds, memoryMB
		}
	}
	t.Fatalf("stats line %q lacks process %d", stats, pid)
	return 0, 0
}

func TestWatchStreamsWhatChanges(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	pid := f.worker(`sh -c '` + burn + `; : > "$0"; exec sleep 60' "$1" & wait`)
	id := "0f0f0f0f-1111-2222-3333-555555555555"
	busySince := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	session := func(status string, at time.Time) {
		f.register(server, pid, fmt.Sprintf(`"sessionId":"%s","cwd":"/srv/api","name":"api","status":"%s","statusUpdatedAt":%d`, id, status, at.UnixMilli()))
	}
	session("busy", busySince)
	r := f.remoteHost()
	w := newWatcher("server", "", r, log.New(io.Discard, "", 0), "")
	cmd := r.Command(watchScript, testWatchArgs("", "")...)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	lines := make(chan string)
	go func() {
		for s := bufio.NewScanner(stdout); s.Scan(); {
			lines <- s.Text()
		}
	}()
	var heard []string
	await := func(kind string, n int) {
		t.Helper()
		for timeout := time.After(15 * time.Second); n > 0; {
			select {
			case line := <-lines:
				heard = append(heard, line)
				w.hear(line, time.Now())
				if strings.HasPrefix(line, kind) {
					n--
				}
			case <-timeout:
				t.Fatalf("no %s line; heard %q", kind, heard)
			}
		}
	}
	await("sessions", 1)
	await("stats", 1)
	if used, memory := usedBy(t, heard[len(heard)-1], pid); used < 0.1 || memory < 1 {
		t.Errorf("stats line = %q, want the session's tree summed with its child's CPU and memory", heard[len(heard)-1])
	}
	now := time.Now()
	w.hear(fmt.Sprintf("stats 10 1.5 100 200 300 400 0 0 1794928938 %d:10:150", pid), now)
	w.hear(fmt.Sprintf("stats 10 1.5 100 200 300 400 0 0 1794928938 %d:13:150", pid), now.Add(3*time.Second))
	live := readLive(t, "server")
	if len(live.Sessions) != 1 {
		t.Fatalf("live sessions = %+v", live.Sessions)
	}
	s := live.Sessions[0]
	if s.ID != id || s.State != "busy" || !s.Since.Equal(busySince) || s.Title != "api" || s.Folder != "/srv/api" {
		t.Errorf("live session = %+v, want %s busy since %s", s, id, busySince)
	}
	if s.MemoryMB != 150 || s.CPU < 90 || s.CPU > 110 {
		t.Errorf("session uses %d%% CPU and %d MB, want about 100%% and 150 MB", s.CPU, s.MemoryMB)
	}
	if !live.Answering || live.Cores != 10 || live.Memory.TotalMB != 200 || live.Disk.TotalMB != 400 {
		t.Errorf("live machine = %+v", live)
	}
	idleSince := time.Now().Truncate(time.Millisecond)
	session("idle", idleSince)
	await("sessions", 1)
	if s := readLive(t, "server").Sessions[0]; s.State != "idle" || !s.Since.Equal(idleSince) {
		t.Errorf("after going idle the live session = %+v", s)
	}
	var sessionLines []string
	for _, line := range heard {
		if strings.HasPrefix(line, "claude") {
			sessionLines = append(sessionLines, line)
		}
	}
	if len(sessionLines) != 2 || !strings.Contains(sessionLines[0], `"busy"`) || !strings.Contains(sessionLines[1], `"idle"`) {
		t.Errorf("session lines = %q, want one snapshot when busy and one when idle", sessionLines)
	}
}

func heardStats(t *testing.T, m sh.Machine, w *watcher, n int, apart time.Duration) []string {
	t.Helper()
	cmd := m.Command(watchScript, testWatchArgs("", "")...)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	at := time.Unix(1_800_000_000, 0)
	var stats []string
	for lines := bufio.NewScanner(stdout); lines.Scan(); {
		w.hear(lines.Text(), at)
		if strings.HasPrefix(lines.Text(), "stats") {
			if stats = append(stats, lines.Text()); len(stats) == n {
				return stats
			}
			at = at.Add(apart)
		}
	}
	t.Fatalf("the watcher reported %d stats lines, want %d", len(stats), n)
	return nil
}

func (f *fixture) served(name, path string) {
	f.t.Helper()
	f.tool(name, "#!/bin/sh\nexec /bin/cat '"+path+"'\n")
}

func testdata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(fixturePath(t, name))
	must(t, err)
	return string(data)
}

func (f *fixture) df(path string) {
	f.t.Helper()
	f.tool("df", `#!/bin/sh
shift
if [ "$1" = "$HOME" ]; then exec head -2 '`+path+`'; fi
head -1 '`+path+`'
for m; do m="$m" awk '{ r = $0; sub(/^[^ ]+ +[^ ]+ +[^ ]+ +[^ ]+ +[^ ]+ +/, "", r) } NR > 1 && r == ENVIRON["m"]' '`+path+`'; done
`)
}

func listed(live liveMachine) []string {
	var got []string
	if live.Top != nil {
		for _, p := range live.Top.CPU {
			got = append(got, fmt.Sprintf("cpu %d %s %d%% %s", p.PID, p.Name, p.CPU, p.Session))
		}
		for _, p := range live.Top.Memory {
			got = append(got, fmt.Sprintf("memory %d %s %dMB %s", p.PID, p.Name, p.MemoryMB, p.Session))
		}
	}
	for _, p := range live.MemoryParts {
		got = append(got, fmt.Sprintf("part %s %d", p.Kind, p.MB))
	}
	for _, v := range live.Volumes {
		got = append(got, fmt.Sprintf("volume %s %s %d/%d", v.Name, v.Mount, v.UsedMB, v.TotalMB))
	}
	for _, i := range live.Interfaces {
		got = append(got, fmt.Sprintf("interface %s %d %d", i.Name, i.Received, i.Sent))
	}
	for _, s := range live.Sensors {
		got = append(got, fmt.Sprintf("sensor %s %g %s", s.Name, s.Temp, value(s.Critical)))
	}
	return got
}

func TestTheLiveFileListsEachSamplesProcessesMemoryVolumesInterfacesAndSensors(t *testing.T) {
	newFixture(t)
	w := newWatcher("server", "", nil, log.New(io.Discard, "", 0), "")
	w.live.Sessions = []liveEntry{{ID: "a", pid: 42}}
	start := time.Unix(1_800_000_000, 0)
	nics := ""
	for i := range 10 {
		nics += fmt.Sprintf(" nic=%d:%d:en%d", 1000*i, 500, i)
	}
	w.hear("stats 10 1 100 200 300 400 0 0 1794928938"+nics+" nic=7:7:utun0 part=app:300 part=free:100 sensor=51.0:100:Package%20id%200", start)
	if live := readLive(t, "server"); live.Top != nil || live.Interfaces != nil || len(live.MemoryParts) != 2 || len(live.Sensors) != 1 {
		t.Errorf("after one sample the live file lists %q, want parts and sensors but no processes or interfaces", listed(live))
	}
	nics, procs, volumes := "", "", ""
	for i := range 10 {
		nics += fmt.Sprintf(" nic=%d:%d:en%d", 4000*i, 500+30*i, i)
	}
	for i := range 9 {
		procs += fmt.Sprintf(" proc=%d:%g:%d:%d:Helper%%20(Renderer)%%3A%d", 100+i, 3*float64(i), 900-100*i, 42*(i%2), i)
		volumes += fmt.Sprintf(" vol=%d:%d:/Volumes/Disk%%20%d:Disk%%20%d", i, 1000*i, i, i)
	}
	w.hear("stats 10 1 100 200 300 400 0 0 1794928938"+nics+" nic=7:7:utun0 nic=10:10:awdl0"+procs+volumes+" part=app:250", start.Add(30*time.Second))
	want := []string{
		"cpu 108 Helper (Renderer):8 80% ", "cpu 107 Helper (Renderer):7 70% a", "cpu 106 Helper (Renderer):6 60% ", "cpu 105 Helper (Renderer):5 50% a",
		"cpu 104 Helper (Renderer):4 40% ", "cpu 103 Helper (Renderer):3 30% a", "cpu 102 Helper (Renderer):2 20% ", "cpu 101 Helper (Renderer):1 10% a",
		"memory 100 Helper (Renderer):0 900MB ", "memory 101 Helper (Renderer):1 800MB a", "memory 102 Helper (Renderer):2 700MB ", "memory 103 Helper (Renderer):3 600MB a",
		"memory 104 Helper (Renderer):4 500MB ", "memory 105 Helper (Renderer):5 400MB a", "memory 106 Helper (Renderer):6 300MB ", "memory 107 Helper (Renderer):7 200MB a",
		"part app 250",
		"volume Disk 8 /Volumes/Disk 8 8/8000", "volume Disk 7 /Volumes/Disk 7 7/7000", "volume Disk 6 /Volumes/Disk 6 6/6000", "volume Disk 5 /Volumes/Disk 5 5/5000",
		"volume Disk 4 /Volumes/Disk 4 4/4000", "volume Disk 3 /Volumes/Disk 3 3/3000", "volume Disk 2 /Volumes/Disk 2 2/2000", "volume Disk 1 /Volumes/Disk 1 1/1000",
		"interface en9 900 9", "interface en8 800 8", "interface en7 700 7", "interface en6 600 6",
		"interface en5 500 5", "interface en4 400 4", "interface en3 300 3", "interface en2 200 2",
	}
	if got := listed(readLive(t, "server")); !reflect.DeepEqual(got, want) {
		t.Errorf("the second sample lists\n%q\nwant\n%q", got, want)
	}
}

func TestTheWatcherTurnsCountersIntoRates(t *testing.T) {
	newFixture(t)
	w := newWatcher("server", "", nil, log.New(io.Discard, "", 0), "")
	start := time.Unix(1_800_000_000, 0)
	for i, fields := range []string{
		"ticks=1000:4000 net=1000:500:eth0 temp=54.3:105",
		"ticks=1300:5000 net=31000:3500:eth0 temp=61.0",
		"ticks=10:100 net=91000:6500:wlan0",
		"net=121000:6500:wlan0 cpu=17 thermal=1",
	} {
		w.hear("stats 10 1 100 200 300 400 0 0 1794928938 "+fields, start.Add(time.Duration(i)*30*time.Second))
		if i == 0 && (w.live.Critical == nil || *w.live.Critical != 105) {
			t.Errorf("critical = %v, want 105 °C", w.live.Critical)
		}
	}
	live := readLive(t, "server")
	got := []string{}
	for _, r := range live.History {
		got = append(got, strings.Join([]string{value(r.CPU), value(r.Temp), value(r.Thermal), value(r.Received), value(r.Sent)}, " "))
	}
	want := []string{"- 54.3 - - -", "30 61 - 1000 100", "- - - - -", "17 - 1 1000 0"}
	if fmt.Sprint(got) != fmt.Sprint(want) || live.Critical != nil {
		t.Errorf("readings %q with critical %v, want %q and no critical once the line stops saying it", got, live.Critical, want)
	}
}

func value[T any](p *T) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprint(*p)
}

func hourOfStats(w *watcher, start time.Time) {
	for i, at := range []time.Duration{0, 30 * time.Second, time.Hour, time.Hour + 30*time.Second} {
		w.hear(fmt.Sprintf("stats 10 %d 100 200 300 400 0 0 1794928938 42:%d:150 cpu=%d", i, 3*i, 10*i), start.Add(at))
	}
}

func TestTheLiveFileKeepsTheLastHourOfMachineAndSessionCPU(t *testing.T) {
	newFixture(t)
	w := newWatcher("server", "", nil, log.New(io.Discard, "", 0), "")
	w.live.Sessions = []liveEntry{{ID: "a", pid: 42}}
	start := time.Unix(1_800_000_000, 0)
	hourOfStats(w, start)
	live := readLive(t, "server")
	from := start.Add(30 * time.Second).Unix()
	want := []reading{{At: from, CPU: new(10)}, {At: from + 3570, CPU: new(20)}, {At: from + 3600, CPU: new(30)}}
	if !reflect.DeepEqual(live.History, want) {
		t.Errorf("history = %+v, want the readings of the last hour %+v", live.History, want)
	}
	wantCPU := []cpuReading{{At: from, CPU: 10}, {At: from + 3570, CPU: 0}, {At: from + 3600, CPU: 10}}
	if fmt.Sprint(live.Sessions[0].CPUHistory) != fmt.Sprint(wantCPU) {
		t.Errorf("session CPU history = %+v, want %+v", live.Sessions[0].CPUHistory, wantCPU)
	}
}

func TestARestartedWatcherKeepsWhatTheLiveFileSaysUntilItHearsStats(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	w := newWatcher("server", "", nil, log.New(io.Discard, "", 0), "")
	w.live.Sessions = []liveEntry{{ID: "a", pid: 42}}
	hourOfStats(w, time.Unix(1_800_000_000, 0))
	kept := readLive(t, "server")
	restarted := newWatcher("server", "me@server", f.remoteHost(), log.New(io.Discard, "", 0), "")
	restarted.hear("sessions", time.Now())
	if live := readLive(t, "server"); !reflect.DeepEqual(live, kept) {
		t.Errorf("before its first stats a restarted watcher wrote %+v", live)
	}
	f.write(f.home, "ssh-down", "")
	restarted.follow("")
	kept.SSH, kept.Answering, kept.Sessions, kept.Agents = "me@server", false, []liveEntry{}, []string{"claude"}
	if live := readLive(t, "server"); !reflect.DeepEqual(live, kept) || fmt.Sprint(restarted.cpu) != fmt.Sprint(w.cpu) {
		t.Errorf("a restarted watcher that never connected wrote %+v with CPU %+v, want %+v with %+v", live, restarted.cpu, kept, w.cpu)
	}
}

func TestASessionInTwoProcessesIsOneEntryWithTheLatestState(t *testing.T) {
	newFixture(t)
	w := newWatcher("server", "", nil, log.New(io.Discard, "", 0), "")
	id := "0f0f0f0f-1111-2222-3333-555555555561"
	start := time.Unix(1_800_000_000, 0)
	for _, line := range []string{
		`claude {"pid":42,"sessionId":"` + id + `","cwd":"/srv/api","status":"busy","statusUpdatedAt":2000}`,
		`claude {"pid":41,"sessionId":"` + id + `","cwd":"/srv/api","status":"idle","statusUpdatedAt":1000}`,
		"sessions",
		"stats 10 1 100 200 300 400 0 0 1794928938 41:1:100 42:1:200",
	} {
		w.hear(line, start)
	}
	w.hear("stats 10 1 100 200 300 400 0 0 1794928938 41:31:100 42:4:200", start.Add(30*time.Second))
	live := readLive(t, "server")
	if len(live.Sessions) != 1 || live.Sessions[0].State != "busy" || live.Sessions[0].MemoryMB != 200 || fmt.Sprint(live.Sessions[0].CPUHistory) != fmt.Sprint([]cpuReading{{At: start.Unix() + 30, CPU: 10}}) {
		t.Errorf("live sessions = %+v, want one busy entry with only its own process's CPU", live.Sessions)
	}
}

func TestTheWatcherListsClaudeAndCodexSessionsTogether(t *testing.T) {
	f := newFixture(t)
	claudeID := "0f0f0f0f-1111-2222-3333-555555555562"
	pid := f.sleeper()
	f.claudeSession(f.home, pid, claudeID, "/srv/api", `"status":"waiting","waitingFor":"permission","kind":"interactive","entrypoint":"cli"`)
	codexID := "01a24d85-2721-7c92-886e-359cffbaaa49"
	f.codexThread(f.home, codexID, "/srv/shop", true)
	f.write(filepath.Join(f.home, ".codex"), "fake-flags", `"waitingOnUserInput"`)
	w := newWatcher("box", "", nil, log.New(io.Discard, "", 0), "")
	sessionsOnce(t, f.machine(), w)
	w.hear(fmt.Sprintf("stats 10 1 100 200 300 400 0 0 1794928938 %d:1:50 proc=7:3:2:0:make", pid), time.Now().Add(30*time.Second))
	live := readLive(t, "box")
	got := map[string]liveEntry{}
	for _, s := range live.Sessions {
		got[s.ID] = s
	}
	if s := got[claudeID]; s.Harness != "claude" || s.Product != "Claude Code" || s.Folder != "/srv/api" || s.State != "waiting" || s.WaitingOn != "permission" || s.Refusal != "" || !s.Measured {
		t.Errorf("the Claude session reads as %+v", s)
	}
	if s := got[codexID]; s.Harness != "codex" || s.Product != "Codex" || s.Folder != "/srv/shop" || s.State != "waiting" || s.WaitingOn != "question" || s.Refusal != "" || s.Measured {
		t.Errorf("the Codex session reads as %+v", s)
	}
	if len(got) != 2 {
		t.Errorf("the live file lists %d sessions, want 2", len(got))
	}
	if live.Top == nil || len(live.Top.CPU) != 1 || live.Top.CPU[0].Session != "" {
		t.Errorf("a process outside every session reads as %+v", live.Top)
	}
}

func TestTheWatcherListsAnAntigravityConversationWithItsStateAndPlace(t *testing.T) {
	needs(t, "sqlite3", "python3")
	block := "block:01a2557d-5de7-77ef-b8f6-9a6f81e9a8b3"
	for _, folder := range []string{"antigravity-cli", "antigravity"} {
		t.Run(folder, func(t *testing.T) {
			f := newFixture(t)
			id := "1a7c3e52-3f1e-4a9b-9d1e-0c2b5f6a7b10"
			cwd, err := filepath.EvalSymlinks(t.TempDir())
			must(t, err)
			f.agyConversation(folder, id, cwd, block, "CASCADE_RUN_STATUS_RUNNING", 9)
			w := newWatcher("box", "", nil, log.New(io.Discard, "", 0), "")
			sessionsOnce(t, f.machine(), w)
			var got *liveEntry
			for _, s := range readLive(t, "box").Sessions {
				if s.ID == id {
					got = &s
				}
			}
			inCLI := folder == "antigravity-cli"
			if got == nil || got.Harness != "agy" || got.Product != "Antigravity" || got.State != "waiting" || (got.Refusal == "") != inCLI {
				t.Fatalf("the Antigravity conversation reads as %+v, want only the app's refused", got)
			}
			if inCLI && (got.Folder != cwd || got.Rex == nil || got.Rex.Block != block) {
				t.Errorf("agy's conversation reads as %+v, want it in %s and Rex", got, cwd)
			}
			if !inCLI && (got.Folder != "" || got.Rex != nil || got.App != "com.google.antigravity") {
				t.Errorf("the app's conversation reads as %+v, want it in the app with no folder", got)
			}
		})
	}
}

func TestTheWatcherSeesAnAntigravityTurnEndThatLeavesTheDatabaseTheSameSize(t *testing.T) {
	needs(t, "sqlite3", "python3")
	folder := "antigravity-cli"
	f := newFixture(t)
	id := "1a7c3e52-3f1e-4a9b-9d1e-0c2b5f6a7b10"
	f.agyConversation(folder, id, t.TempDir(), "", "CASCADE_RUN_STATUS_RUNNING", 3)
	m := f.machine()
	cmd := m.Command(watchScript, watchArgs("", "", m)...)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	heard := make(chan string)
	go func() {
		for lines := bufio.NewScanner(stdout); lines.Scan(); {
			if strings.HasPrefix(lines.Text(), "agy "+id) {
				heard <- lines.Text()
			}
		}
	}()
	await := func(state string) {
		t.Helper()
		for deadline := time.After(10 * time.Second); ; {
			select {
			case line := <-heard:
				if strings.Contains(line, "\t"+state+"\t") {
					return
				}
			case <-deadline:
				t.Fatalf("the watcher never reported the conversation %s", state)
			}
		}
	}
	await("busy")
	db := filepath.Join(f.home, ".gemini", folder, "conversation_summaries.db")
	before, err := os.Stat(db)
	must(t, err)
	sqlite(t, db, "update conversation_summaries set status = 'CASCADE_RUN_STATUS_IDLE' where conversation_id = '"+id+"';")
	if after, err := os.Stat(db); err != nil || after.Size() != before.Size() {
		t.Fatalf("the turn's end changed the database's size, so this doesn't test what it means to: %v", err)
	}
	await("idle")
}

func TestAWatcherOnAMachineWithOnlyCodexListsItsThreadsAndLogsNoError(t *testing.T) {
	f := newFixture(t)
	must(t, os.Remove(filepath.Join(f.home, "bin", "claude")))
	codexID := "01a24d85-2721-7c92-886e-359cffbaaa49"
	f.codexThread(f.home, codexID, "/srv/shop", true)
	var logged strings.Builder
	w := newWatcher("box", "", nil, log.New(&logged, "", 0), "")
	sessionsOnce(t, f.machine(), w)
	live := readLive(t, "box")
	if len(live.Sessions) != 1 || live.Sessions[0].ID != codexID || logged.Len() > 0 {
		t.Errorf("the live file lists %+v, and the watcher logged:\n%s", live.Sessions, logged.String())
	}
}

func TestTheWatcherListsTheRexHostsForTheAppsSettings(t *testing.T) {
	f := newFixture(t)
	f.rexHost("studio", "https://studio.tail1.ts.net")
	f.write(f.rexState("unreachable"), "studio", "")
	must(t, writeMachines([]string{"Server"}))
	path, err := store.Dir("machines.json")
	must(t, err)
	var file appMachines
	must(t, store.ReadJSON(path, &file))
	want := []appMachine{{Label: "server", Reachable: true, SetUp: true}, {Label: "studio"}}
	if !slices.Equal(file.Machines, want) {
		t.Errorf("machines = %+v, want %+v", file.Machines, want)
	}
}

func TestTheWatcherForgetsRenamedMachinesAndMarksEveryMachineAsNotAnsweringWhenItStops(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	old, _ := livePath("old-name")
	f.write(filepath.Dir(old), filepath.Base(old), `{"answering":true}`)
	watchers := filepath.Join(server, ".magi", "watchers")
	f.write(watchers, "old-mac", `{}`)
	week := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(filepath.Join(watchers, "old-mac"), week, week)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "MAGI_TEST_RUN=watch")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	names := []string{f.machine().Name(), "server"}
	if !eventually(15*time.Second, func() bool { return readLive(t, names[0]).Answering && readLive(t, names[1]).Answering }) {
		t.Fatal("the machines were never marked as answering")
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the live file of a machine no longer configured is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(watchers, "old-mac")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a watcher record unrefreshed for a week is still there: %v", err)
	}
	loops := descendants(cmd.Process.Pid)
	t.Cleanup(func() {
		for _, pid := range loops {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	for _, name := range names {
		if readLive(t, name).Answering {
			t.Errorf("after the watcher stopped, %s still reads as answering", name)
		}
	}
}

func TestTheLiveFileSaysHowToOpenASession(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	pid := inRexPane(t, "block:01a2")
	id := "0f0f0f0f-1111-2222-3333-555555555559"
	f.register(server, pid, `"sessionId":"`+id+`","cwd":"/srv/api","status":"idle","bridgeSessionId":"session_42"`)
	f.follow(newWatcher("server", "me@server", f.remoteHost(), log.New(io.Discard, "", 0), ""), "")
	var live liveMachine
	if !eventually(10*time.Second, func() bool { live = readLive(t, "server"); return len(live.Sessions) == 1 }) {
		t.Fatal("the session never reached the live file")
	}
	if s := live.Sessions[0]; s.RemoteControl != "https://claude.ai/code/session_42" || s.Rex == nil || *s.Rex != (rex{Block: "block:01a2"}) || live.SSH != "me@server" {
		t.Errorf("the session opens through %q and Rex %+v, the machine over ssh %q", s.RemoteControl, s.Rex, live.SSH)
	}
	if !slices.Equal(live.Agents, []string{"claude"}) {
		t.Errorf("the machine runs agents %q, want the one its config names", live.Agents)
	}
}

func sessionsOnce(t *testing.T, m sh.Machine, w *watcher) []string {
	t.Helper()
	heard := watchUntil(t, m, w, "sessions")
	w.hear("stats 10 1 100 200 300 400 0 0 1794928938", time.Now())
	return heard
}

func watchUntil(t *testing.T, m sh.Machine, w *watcher, last string) []string {
	t.Helper()
	cmd := m.Command(watchScript, watchArgs("", "", m)...)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	var heard []string
	for lines := bufio.NewScanner(stdout); lines.Scan(); {
		heard = append(heard, lines.Text())
		w.hear(lines.Text(), time.Now())
		if strings.HasPrefix(lines.Text(), last) {
			return heard
		}
	}
	t.Fatalf("the watcher never said %q", last)
	return nil
}

func (f *fixture) sleeper(taken ...string) int {
	for {
		pid := sleeping(f.t)
		if !regexp.MustCompile(`\b` + strconv.Itoa(pid) + `\b`).MatchString(strings.Join(taken, " ")) {
			return pid
		}
	}
}

func TestAMacSessionSaysWhichAppAndTerminalItRunsIn(t *testing.T) {
	f := newFixture(t)
	others := "900 901 910 911 912 955"
	desktop, ghostty, alone := f.sleeper(others), f.sleeper(others), f.sleeper(others)
	for pid, fields := range map[int]string{
		desktop: `"entrypoint":"claude-desktop","hostSessionId":"local_7cbf"`,
		ghostty: `"entrypoint":"cli","hostSessionId":"local_none"`,
		alone:   `"entrypoint":"cli"`,
	} {
		f.register(f.home, pid, fmt.Sprintf(`"sessionId":"0f0f0f0f-1111-2222-3333-%012d","cwd":"/srv","status":"idle",%s`, pid, fields))
	}
	f.write(f.home, "ps-table", fmt.Sprintf("%d 900 ??\n900 901 ??\n901 1 ??\n%d 910 ttys004\n910 911 ttys004\n911 912 ttys004\n912 1 ??\n%d 955 ttys010\n955 1 ??\n", desktop, ghostty, alone))
	f.write(f.home, "ps-comm", "900 /Applications/Claude.app/Contents/Helpers/disclaimer\n901 /Applications/Claude.app/Contents/MacOS/Claude\n910 -zsh\n911 login\n912 /Users/sam/Sam's Apps/Ghostty.app/Contents/MacOS/ghostty\n955 -zsh\n")
	f.tool("uname", "#!/bin/sh\necho Darwin\n")
	f.tool("ps", `#!/bin/sh
case "$*" in
"-A -o pid= -o ppid= -o tty=") cat "$HOME/ps-table" ;;
"-o pid= -o comm= -p "*) awk -v want=",$6," 'index(want, "," $1 ",")' "$HOME/ps-comm" ;;
*) PATH=${PATH#*:} exec ps "$@" ;;
esac
`)
	f.tool("plutil", `#!/bin/sh
case "$*" in
"-extract CFBundleIdentifier raw -o - /Applications/Claude.app/Contents/Info.plist") echo com.anthropic.claudefordesktop ;;
"-extract CFBundleIdentifier raw -o - /Users/sam/Sam's Apps/Ghostty.app/Contents/Info.plist") echo com.mitchellh.ghostty ;;
esac
`)
	w := newWatcher("mac", "", nil, log.New(io.Discard, "", 0), "")
	sessionsOnce(t, f.machine(), w)
	got := map[int]string{}
	for _, s := range readLive(t, "mac").Sessions {
		var pid int
		fmt.Sscanf(s.ID[len(s.ID)-12:], "%d", &pid)
		got[pid] = fmt.Sprintf("%s|%s|%s|%v|%s", s.HostSession, s.TTY, s.App, s.Rex, s.Refusal)
	}
	want := map[int]string{
		desktop: "local_7cbf||com.anthropic.claudefordesktop|<nil>|it isn't a terminal claude session",
		ghostty: "|/dev/ttys004|com.mitchellh.ghostty|<nil>|",
		alone:   "|/dev/ttys010||<nil>|",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sessions run in %v, want %v", got, want)
	}
}

func TestAFrozenCodexServerIsAskedOnceAListing(t *testing.T) {
	f := newFixture(t)
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa49", "/srv/shop", true)
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa50", "/srv/shop", true)
	f.write(filepath.Join(f.home, ".codex"), "fake-frozen", "")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	sessions, err := codex.H.Live(f.machine().With(ctx))
	if err != nil || len(sessions) != 2 || sessions[0].Status != "busy" || sessions[1].Status != "busy" {
		t.Errorf("Live while Codex's server is frozen = %+v, %v, want both threads busy", sessions, err)
	}
	if asked := f.read(filepath.Join(f.home, ".codex"), "fake-frozen"); asked != "asked\n" {
		t.Errorf("the frozen server heard %q, want one question", asked)
	}
}

func TestACodexThreadSaysTheRexBlockItRunsInAndWhetherItWaits(t *testing.T) {
	f := newFixture(t)
	moved, own, subagent, daemon, outside := "01a24d85-2721-7c92-886e-359cffbaaa52", "01a24d85-2721-7c92-886e-359cffbaaa6f", "01a24d85-2721-7c92-886e-359cffbaaa71", "01a24d85-2721-7c92-886e-359cffbaaa72", "01a24d85-2721-7c92-886e-359cffbaaa73"
	f.codexThread(f.home, moved, "/srv/shop", true)
	must(t, recordTab(f.machine(), moved, sh.Tab{Session: "session:01", Window: "window:01", Block: "block:01c3"}))
	f.codexThread(f.home, own, "/srv/shop", false)
	rollout := f.codexThread(f.home, subagent, "/srv/shop", false)
	f.write(filepath.Dir(rollout), filepath.Base(rollout), strings.Replace(f.read(filepath.Dir(rollout), filepath.Base(rollout)), `"thread_source":"user"`, `"thread_source":"subagent"`, 1))
	f.write(filepath.Join(f.home, ".codex"), "also-holds", subagent)
	f.codexInItsOwnProcess(f.home, own, "block:01d5", false)
	f.write(filepath.Join(f.rexState(), "status"), "block:01d5", `{"records":[{"id":"build","state":"working","kind":"tool","owner":{"pid":1}},{"state":"blocked","kind":"permission","app":"codex","owner":{"pid":1}}]}`)
	os.Remove(filepath.Join(f.home, ".codex", "also-holds"))
	f.codexTurnEnded(f.codexThread(f.home, outside, "/srv/shop", false))
	f.codexInItsOwnProcess(f.home, outside, "", false)
	f.codexTurnEnded(f.codexThread(f.home, daemon, "/srv/shop", true))
	watchUntil(t, f.machine(), newWatcher("box", "", nil, log.New(io.Discard, "", 0), ""), "stats ")
	got := map[string]string{}
	for _, s := range readLive(t, "box").Sessions {
		got[s.ID] = fmt.Sprintf("%v|%s|%s|%v|%v", s.Rex, s.State+s.WaitingOn, s.Refusal, s.Measured, s.MemoryMB > 0)
	}
	want := map[string]string{
		moved:    "&{block:01c3}|busy||false|false",
		own:      "&{block:01d5}|waitingpermission||true|true",
		subagent: "<nil>|busy|Codex started it itself|false|false",
		outside:  "<nil>|idle|it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first|true|true",
		daemon:   "<nil>|idle||false|false",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("threads' Rex block, state, refusal, measured and memory read %v, want %v", got, want)
	}
	asked := strings.Split(strings.TrimSpace(f.read(f.rexState(), "calls")), "\n")
	if asked = slices.Compact(asked); !slices.Equal(asked, []string{"--autostart=false --timeout=3s block call -b block:01d5 program_status"}) {
		t.Errorf("the watcher asked rex %q, want only about the pane of the thread in a turn", asked)
	}
}

func TestTheWatcherRestartsForAnUpdateOnlyOnceNoSessionIsBeingTakenBack(t *testing.T) {
	newFixture(t)
	every := heartbeatEvery
	heartbeatEvery = 10 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = every })
	link, err := magiLink()
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(link), 0o755))
	for _, name := range []string{"magi-1", "magi-2"} {
		must(t, os.WriteFile(filepath.Join(filepath.Dir(link), name), nil, 0o755))
	}
	must(t, errors.Join(os.Remove(link), os.Symlink("magi-1", link)))
	t.Cleanup(func() { reopenTaking(t) })
	taking.enter()
	restarted, ticked := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var settles atomic.Int32
	var logs logged
	go heartbeat(log.New(&logs, "", 0), "", func() {
		close(restarted)
		runtime.Goexit()
	}, func([]recovered) {
		settles.Add(1)
		once.Do(func() { close(ticked) })
	})
	<-ticked
	must(t, os.Remove(link))
	must(t, os.Symlink("magi-2", link))
	if !eventually(5*time.Second, func() bool { return strings.Contains(logs.String(), "restarting once no session is being taken back") }) {
		t.Fatal("the watcher never noticed the update")
	}
	select {
	case <-restarted:
		t.Fatal("the watcher restarted while it was taking a session back")
	case <-time.After(200 * time.Millisecond):
	}
	if before := settles.Load(); !eventually(time.Second, func() bool { return settles.Load() > before }) {
		t.Error("the watcher stopped settling interrupted moves while it waited to restart")
	}
	another := make(chan struct{})
	go func() {
		take("server", nil, "0f0f0f0f-1111-2222-3333-555555555555", log.New(io.Discard, "", 0))
		close(another)
	}()
	select {
	case <-another:
	case <-time.After(time.Second):
		t.Error("taking another session back waited for the restart instead of leaving it to the restarted watcher")
	}
	taking.leave()
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher never restarted for the update")
	}
}

func TestTheWatcherRestartsWhenAMachineIsAddedOrRexReachesItElsewhere(t *testing.T) {
	f := newFixture(t)
	every := heartbeatEvery
	heartbeatEvery = 10 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = every })
	f.config("local_roots = [\"/tmp\"]\n")
	t.Cleanup(func() { reopenTaking(t) })
	for _, c := range []struct {
		change string
		apply  func()
	}{
		{"a machine was added", func() {
			f.config("local_roots = [\"/tmp\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
		}},
		{"Rex reaches it at another ssh endpoint", func() { f.rexHost("server", "ssh://me@fakehost:2222") }},
	} {
		cfg, _, err := loadMachines()
		must(t, err)
		reopenTaking(t)
		restarted := make(chan struct{})
		go heartbeat(log.New(io.Discard, "", 0), cfg.seen(), func() {
			close(restarted)
			runtime.Goexit()
		}, func([]recovered) {})
		c.apply()
		select {
		case <-restarted:
		case <-time.After(5 * time.Second):
			t.Fatalf("the watcher kept running after %s", c.change)
		}
	}
}

func TestAMacListsItsBusiestProcessesMemoryPartsVolumesAndInterfaces(t *testing.T) {
	f := newFixture(t)
	pid := f.sleeper(testdata(t, "darwin/comm.txt"), testdata(t, "darwin/ps-1.txt"), testdata(t, "darwin/ps-2.txt"), "99001 99002")
	id := "0f0f0f0f-1111-2222-3333-555555555563"
	f.register(f.home, pid, `"sessionId":"`+id+`","cwd":"/srv","status":"idle"`)
	root := t.TempDir()
	comm := ""
	for line := range strings.Lines(testdata(t, "darwin/comm.txt") + fmt.Sprintf("99001 ssh: /Users/sam/.magi/ssh/99e025c35b39f398887e16f50e350caa0e0c34a6 [mux]\n%d /Users/sam/Library/Application Support/Claude/claude-code/2.1.330/4262a1273231/claude.app/Contents/MacOS/claude\n", pid)) {
		n, path, _ := strings.Cut(strings.TrimSpace(line), " ")
		if strings.HasPrefix(path, "/") {
			path = root + path
			f.write(filepath.Dir(path), filepath.Base(path), "")
		}
		comm += n + " " + path + "\n"
	}
	comm += "99002 " + root + "/Applications/Dia.app/Contents/Frameworks/ArcCore.framework/Helpers/Browser Helper (Aperitif Renderer).app/Contents/MacOS/Browser Helper (Aperitif Renderer) --type=renderer --secret=1\n"
	f.write(f.home, "comm", comm)
	f.write(f.home, "ps-1", testdata(t, "darwin/ps-1.txt")+fmt.Sprintf("%d 1 0:01.00 0:01.00 2048 claude\n99001 %d 0:30.00 0:30.00 1024 ssh\n99002 47883 0:10.00 0:10.00 1024 Browser Helper (\n", pid, pid))
	f.write(f.home, "ps-2", testdata(t, "darwin/ps-2.txt")+fmt.Sprintf("%d 1 0:01.50 0:01.50 2048 claude\n99001 %d 0:38.00 0:38.00 1024 ssh\n99002 47883 0:15.00 0:15.00 1024 Browser Helper (\n", pid, pid))
	f.tool("ps", `#!/bin/sh
case "$*" in
"-A -o pid= -o ppid= -o time= -o time= -o rss= -o ucomm=") if [ -f "$HOME/ps-1" ]; then /bin/cat "$HOME/ps-1"; rm "$HOME/ps-1"; else /bin/cat "$HOME/ps-2"; fi ;;
"-o pid= -o comm= -p "*) awk -v want=",$6," 'index(want, "," $1 ",")' "$HOME/comm" ;;
"-o pid= -o stat= -p "*) PATH=${PATH#*:} exec ps "$@" ;;
esac
`)
	f.tool("uname", "#!/bin/sh\necho Darwin\n")
	f.tool("sleep", "#!/bin/sh\n")
	f.tool("sysctl", macSysctl)
	f.tool("iostat", "#!/bin/sh\n[ \"$*\" = '-n 0 -C -c 2 -w 1' ] && printf '      cpu    load average\\n us sy id   1m   5m   15m\\n 18  5 77  2.36 1.85 1.87\\n  6  5 89  2.36 1.85 1.87\\n'\n")
	f.tool("pmset", "#!/bin/sh\nprintf \"Now drawing from 'Battery Power'\\n -InternalBattery-0 (id=4653155)\\t85%%; discharging; 4:10 remaining present: true\\n\"\n")
	f.tool("notifyutil", "#!/bin/sh\n[ \"$*\" = '-g com.apple.system.thermalpressurelevel' ] && echo 'com.apple.system.thermalpressurelevel 2'\n")
	f.tool("route", "#!/bin/sh\n[ \"$*\" = '-n get default' ] && printf '   route to: default\\ndestination: default\\n  interface: en0\\n'\n")
	f.served("netstat", fixturePath(t, "darwin/netstat.txt"))
	f.served("vm_stat", fixturePath(t, "darwin/vm_stat.txt"))
	f.served("mount", fixturePath(t, "darwin/mount.txt"))
	f.served("diskutil", fixturePath(t, "darwin/diskutil.txt"))
	f.df(fixturePath(t, "darwin/df.txt"))
	w := newWatcher("mac", "", nil, log.New(io.Discard, "", 0), "")
	stats := heardStats(t, f.machine(), w, 2, 10*time.Second)
	if !strings.Contains(stats[1], " nic=19650959258:1647554020:en0 nic=16985283:2210815:awdl0 nic=0:7500:nan0 nic=17711752:18086155:utun4 ") || strings.Contains(stats[1], "lo0") || strings.Contains(stats[1], ":gif0") {
		t.Errorf("stats line %q, want the byte counters of every interface with traffic but loopback", stats[1])
	}
	want := []string{
		"cpu 99001 ssh 80% " + id, "cpu 374 mds 54% ", "cpu 99002 Browser Helper ( 50% ", "cpu 417 WindowServer 11% ",
		"cpu 35178 Claude Helper 8% ", fmt.Sprintf("cpu %d claude 5%% %s", pid, id), "cpu 35197 Claude Helper (Renderer) 4% ", "cpu 35301 claude 4% ",
		"memory 35197 Claude Helper (Renderer) 632MB ", "memory 47883 Dia 421MB ", "memory 35301 claude 382MB ", "memory 4836 claude 317MB ",
		"memory 35175 Claude 305MB ", "memory 66745 Browser Helper (Aperitif Renderer) 293MB ", "memory 65068 WhatsApp 235MB ", "memory 61804 Browser Helper (Aperitif Renderer) 215MB ",
		"part app 4527", "part wired 2964", "part compressed 4773", "part cached 3361", "part free 759",
		"volume Macintosh HD / 297762/471482", "volume Test Drive /Volumes/Test Drive 1/40",
	}
	live := readLive(t, "mac")
	if got := listed(live); !reflect.DeepEqual(got, want) {
		t.Errorf("the Mac lists\n%q\nwant\n%q", got, want)
	}
	if live.Disk != (space{UsedMB: 297762, TotalMB: 471482}) || parts(live) != live.Memory.TotalMB {
		t.Errorf("disk %+v and memory parts adding up to %d MB of %d, want the disk's size less what is available and parts that add up to all memory", live.Disk, parts(live), live.Memory.TotalMB)
	}
	if live.Pressure != "warning" || live.Swap != (space{UsedMB: 1095, TotalMB: 2048}) || !live.BootedAt.Equal(time.Unix(1794928938, 0)) {
		t.Errorf("pressure %q, swap %+v, booted at %s; want warning, 1095 of 2048 MB, %s", live.Pressure, live.Swap, live.BootedAt, time.Unix(1794928938, 0))
	}
	if live.Battery == nil || *live.Battery != (battery{Percent: 85, OnBattery: true}) {
		t.Errorf("battery = %+v, want 85%%, on battery", live.Battery)
	}
	if last := live.History[len(live.History)-1]; last.CPU == nil || *last.CPU != 11 || last.Thermal == nil || *last.Thermal != 2 || !strings.Contains(stats[1], " net=19650959258:1647554020:en0 ") {
		t.Errorf("stats line %q, want the second iostat sample's 11%% busy, thermal pressure 2 and en0's link counters", stats[1])
	}
}

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	must(t, err)
	return path
}

func parts(live liveMachine) int {
	sum := 0
	for _, p := range live.MemoryParts {
		sum += p.MB
	}
	return sum
}

func stat(pid int, comm string, ppid, ticks, pages int) string {
	return fmt.Sprintf("%d (%s) S %d %d %d 0 -1 4194560 2361 13453 2 18 %d 0 0 0 20 0 1 0 25 %d %d 18446744073709551615 1 1 0 0 0 0 0 4096 1260 0 0 0 17 2 0 0 0 0 0 0 0 0 0 0 0 0 0\n", pid, comm, ppid, pid, pid, ticks, pages*4096, pages)
}

type linuxSample struct {
	pid   int
	id    string
	stats []string
	live  liveMachine
}

func sampleLinux(t *testing.T, files map[string]string) linuxSample {
	t.Helper()
	f := newFixture(t)
	names := []string{"meminfo", "net-dev", "mounts", "df", "hwmon", "stat-1", "stat-2"}
	bodies := make([]string, len(names))
	for i, name := range names {
		body, ok := files[name]
		if !ok {
			body = testdata(t, "linux/"+name+".txt")
		}
		bodies[i] = body
	}
	s := linuxSample{pid: f.sleeper(bodies...), id: "0f0f0f0f-1111-2222-3333-555555555564"}
	f.register(f.home, s.pid, `"sessionId":"`+s.id+`","cwd":"/srv","status":"idle"`)
	data := t.TempDir()
	for i, name := range names {
		f.write(data, name, strings.ReplaceAll(bodies[i], "SESSION", fmt.Sprint(s.pid)))
	}
	f.tool("cat", `#!/bin/sh
d='`+data+`'
case "$*" in
"/proc/meminfo /proc/stat") /bin/cat "$d/meminfo"; echo 'btime 1794928938' ;;
"/proc/meminfo /proc/net/dev") /bin/cat "$d/meminfo" "$d/net-dev" ;;
/proc/mounts) /bin/cat "$d/mounts" ;;
/proc/*) if [ -f "$d/stat-1" ]; then /bin/cat "$d/stat-1"; rm "$d/stat-1"; else /bin/cat "$d/stat-2"; fi ;;
*) exec /bin/cat "$@" ;;
esac
`)
	f.tool("grep", `#!/bin/sh
case "$*" in
*/proc/pressure/memory) echo 'some avg10=45.00 avg60=12.50 avg300=3.00 total=1' ;;
*power_supply*) printf '%s\n' /sys/class/power_supply/AC/type:Mains /sys/class/power_supply/BAT0/type:Battery /sys/class/power_supply/BAT0/capacity:64 /sys/class/power_supply/BAT0/status:Discharging /sys/class/power_supply/hidpp_battery_0/type:Battery /sys/class/power_supply/hidpp_battery_0/scope:Device /sys/class/power_supply/hidpp_battery_0/capacity:10 /sys/class/power_supply/hidpp_battery_0/status:Charging ;;
*/name) awk '/\/name:/' '`+data+`/hwmon' ;;
*hwmon* | *thermal*) printf '%s\n' "$@" | awk -F: 'NR == FNR { sub(/\/[^\/]*$/, ""); asked[$0]; next } { d = $1; sub(/\/[^\/]*$/, "", d) } d in asked || /thermal_zone/' - '`+data+`/hwmon' ;;
esac
`)
	f.tool("uname", "#!/bin/sh\necho Linux\n")
	f.tool("getconf", "#!/bin/sh\ncase $1 in CLK_TCK) echo 100 ;; PAGESIZE) echo 4096 ;; *) echo 8 ;; esac\n")
	f.tool("cut", "#!/bin/sh\necho '0.52 0.58 0.59'\n")
	f.tool("sleep", "#!/bin/sh\n")
	f.tool("ps", "#!/bin/sh\ncase \"$*\" in \"-o pid= -o stat= -p \"*) PATH=${PATH#*:} exec ps \"$@\" ;; esac\n")
	f.df(filepath.Join(data, "df"))
	s.stats = heardStats(t, f.machine(), newWatcher("linux", "", nil, log.New(io.Discard, "", 0), ""), 2, 30*time.Second)
	s.live = readLive(t, "linux")
	return s
}

func TestALinuxMachineListsItsBusiestProcessesMemoryPartsVolumesInterfacesAndSensors(t *testing.T) {
	s := sampleLinux(t, nil)
	if !strings.Contains(s.stats[1], " nic=98234556123:4523456789:enp3s0 nic=1234567:2345678:docker0 nic=5678901:6789012:tailscale0 ") || strings.Contains(s.stats[1], ":lo ") || strings.Contains(s.stats[1], "veth") || strings.Contains(s.stats[1], "wlp2s0") {
		t.Errorf("stats line %q, want the byte counters of every interface with traffic but loopback and veth", s.stats[1])
	}
	want := []string{
		"cpu 4100 node 53% " + s.id, "cpu 9999 cc1 40% " + s.id, "cpu 2301 Isolated Web Co 33% ", "cpu 6000 rsync 30% ",
		"cpu 2280 firefox-esr 25% ", fmt.Sprintf("cpu %d claude 23%% %s", s.pid, s.id), "cpu 2210 tmux: server 4% ", "cpu 5100 containerd 1% ",
		"memory 2280 firefox-esr 703MB ", "memory 2301 Isolated Web Co 469MB ", fmt.Sprintf("memory %d claude 391MB %s", s.pid, s.id), "memory 4100 node 195MB " + s.id,
		"memory 3005 postgres 117MB ", "memory 5000 dockerd 98MB ", "memory 9999 cc1 78MB " + s.id, "memory 5100 containerd 59MB ",
		"part app 4326", "part cached 10704", "part free 891",
		"volume /media /media 693390/1876685", "volume /mnt/backup disk /mnt/backup disk 246373/937797", "volume /home /home 402953/784876",
		"volume /srv/back\\slash /srv/back\\slash 141185/469310", "volume / / 20805/402728", "volume /boot/efi /boot/efi 6/1073",
		"sensor acpitz 53 119", "sensor Package id 0 51 100", "sensor Core 4 50 100", "sensor Core 12 49 100",
		"sensor Core 0 48 100", "sensor Core 8 47 100", "sensor Sensor 2 42.9 -", "sensor Composite 38.9 84.8",
	}
	if got := listed(s.live); !reflect.DeepEqual(got, want) {
		t.Errorf("the Linux machine lists\n%q\nwant\n%q", got, want)
	}
	if s.live.Disk != (space{UsedMB: 20805, TotalMB: 402728}) || parts(s.live) != s.live.Memory.TotalMB {
		t.Errorf("disk %+v and memory parts adding up to %d MB of %d, want the disk's size less what is available and parts that add up to all memory", s.live.Disk, parts(s.live), s.live.Memory.TotalMB)
	}
	if runtime.GOOS == "linux" && !regexp.MustCompile(` ticks=\d+:\d+ net=\d+:\d+:\S+( |$)`).MatchString(s.stats[1]) {
		t.Errorf("stats line %q, want CPU ticks and the default route's byte counters", s.stats[1])
	}
	if s.live.Pressure != "warning" || s.live.Swap != (space{UsedMB: 24, TotalMB: 4096}) || !s.live.BootedAt.Equal(time.Unix(1794928938, 0)) {
		t.Errorf("pressure %q, swap %+v, booted at %s; want warning from avg60, 24 of 4096 MB, %s", s.live.Pressure, s.live.Swap, s.live.BootedAt, time.Unix(1794928938, 0))
	}
	if s.live.Battery == nil || *s.live.Battery != (battery{Percent: 64, OnBattery: true}) {
		t.Errorf("battery = %+v, want the system battery at 64%% and discharging", s.live.Battery)
	}
}

func TestTheLinuxSamplerCountsAnIdleProcessWithDaysOfCPUTimeAsUsingNone(t *testing.T) {
	s := sampleLinux(t, map[string]string{"stat-1": stat(7000, "Xorg", 1, 1345176, 100) + stat(7001, "make", 1, 0, 50), "stat-2": stat(7000, "Xorg", 1, 1345177, 100) + stat(7001, "make", 1, 300, 50)})
	if got, want := listed(s.live)[:2], []string{"cpu 7001 make 10% ", "cpu 7000 Xorg 0% "}; !reflect.DeepEqual(got, want) {
		t.Errorf("the live file lists %q from stats line %q, want %q", got, s.stats[1], want)
	}
}

func TestTheLinuxSamplerNamesEachSensorAndPicksTheHeadlineTemperature(t *testing.T) {
	zones := t.TempDir()
	for zone, temp := range map[string]string{"thermal_zone0": "27800", "thermal_zone2": "47000", "thermal_zone10": "52000"} {
		must(t, os.MkdirAll(filepath.Join(zones, zone), 0o755))
		must(t, os.WriteFile(filepath.Join(zones, zone, "temp"), []byte(temp+"\n"), 0o644))
	}
	for _, c := range []struct {
		name, hwmon string
		sensors     []string
		temp        string
	}{
		{"the first of two matching sensors", "/sys/class/hwmon/hwmon2/name:k10temp\n/sys/class/hwmon/hwmon10/name:k10temp\n/sys/class/hwmon/hwmon2/temp1_input:50000\n/sys/class/hwmon/hwmon10/temp1_input:60000\n/sys/class/hwmon/hwmon2/temp1_label:Tctl\n/sys/class/hwmon/hwmon10/temp1_label:Tctl\n", nil, "50"},
		{"without a known chip, the first CPU thermal zone", "/sys/class/hwmon/hwmon0/name:nvme\n/sys/class/hwmon/hwmon0/temp1_input:38000\n" + zones + "/thermal_zone0/type:acpitz\n" + zones + "/thermal_zone10/type:x86_pkg_temp\n" + zones + "/thermal_zone2/type:x86_pkg_temp\n", nil, "47"},
		{"a disk's drivetemp is never read", "/sys/class/hwmon/hwmon0/name:drivetemp\n/sys/class/hwmon/hwmon1/name:nvme\n/sys/class/hwmon/hwmon0/temp1_input:36000\n/sys/class/hwmon/hwmon1/temp1_input:38000\n/sys/class/hwmon/hwmon1/temp1_label:Composite\n", []string{"sensor Composite 38 -"}, ""},
		{"same labels on several chips", `/sys/class/hwmon/hwmon0/name:acpitz
/sys/class/hwmon/hwmon1/name:nvme
/sys/class/hwmon/hwmon2/name:it8686
/sys/class/hwmon/hwmon3/name:nvme
/sys/class/hwmon/hwmon4/name:it8792
/sys/class/hwmon/hwmon0/temp1_input:46000
/sys/class/hwmon/hwmon0/temp2_input:45000
/sys/class/hwmon/hwmon1/temp1_input:38000
/sys/class/hwmon/hwmon2/temp1_input:35000
/sys/class/hwmon/hwmon2/temp2_input:34000
/sys/class/hwmon/hwmon3/temp1_input:41000
/sys/class/hwmon/hwmon4/temp1_input:33000
/sys/class/hwmon/hwmon4/temp2_input:32000
/sys/class/hwmon/hwmon1/temp1_label:Composite
/sys/class/hwmon/hwmon2/temp1_label:AUXTIN
/sys/class/hwmon/hwmon2/temp2_label:AUXTIN
/sys/class/hwmon/hwmon3/temp1_label:Composite
/sys/class/hwmon/hwmon4/temp1_label:AUXTIN
/sys/class/hwmon/hwmon4/temp2_label:AUXTIN
`, []string{
			"sensor acpitz (temp1) 46 -", "sensor acpitz (temp2) 45 -", "sensor Composite (nvme1) 41 -", "sensor Composite (nvme0) 38 -",
			"sensor AUXTIN (it8686 temp1) 35 -", "sensor AUXTIN (it8686 temp2) 34 -", "sensor AUXTIN (it8792 temp1) 33 -", "sensor AUXTIN (it8792 temp2) 32 -",
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := sampleLinux(t, map[string]string{"hwmon": c.hwmon})
			got := slices.DeleteFunc(listed(s.live), func(l string) bool { return !strings.HasPrefix(l, "sensor ") })
			if c.sensors != nil && !reflect.DeepEqual(got, c.sensors) {
				t.Errorf("sensors %q, want %q", got, c.sensors)
			}
			last := s.live.History[len(s.live.History)-1]
			if c.temp != "" && (value(last.Temp) != c.temp || s.live.Critical != nil) {
				t.Errorf("temperature %s, critical %s from stats line %q, want %s and no critical", value(last.Temp), value(s.live.Critical), s.stats[1], c.temp)
			}
		})
	}
}

func TestALogLineHoldsNoLineBreakOrControlCharacter(t *testing.T) {
	if got := flatten("sync: failed\nhere\r\x1b[31m red\x07"); got != "sync: failed; here[31m red" {
		t.Errorf("flatten = %q", got)
	}
}

func disconnected(reason string) string {
	return `{"parentUuid":"p","isSidechain":false,"type":"system","subtype":"informational","content":"Remote Control disconnected — ` + reason + `","level":"warning"}`
}

const afterRemoteControl = `{"type":"data-flow-records","v":1,"records":[]}
{"type":"bridge-session","bridgeSessionId":"cse_1","lastSequenceNum":3}
{"type":"cost-state","totalCostUSD":0}
{"type":"last-prompt","lastPrompt":"what does (code 4090) mean?","leafUuid":"p"}`

var (
	archivedEntry = disconnected("this session was ended or archived from another device or app (code 4090)")
	droppedEntry  = disconnected("connection dropped — no close reason from server (code 4092) — run /remote-control to reconnect")
)

func (f *fixture) claudeSession(home string, pid int, id, cwd, registry string, transcript ...string) {
	f.t.Helper()
	f.register(home, pid, fmt.Sprintf(`"sessionId":"%s","cwd":"%s",%s`, id, cwd, registry))
	f.writeTranscript(home, id, cwd, transcript...)
}

func (f *fixture) writeTranscript(home, id, cwd string, lines ...string) string {
	f.t.Helper()
	path := f.transcript(home, cwd, id)
	f.write(filepath.Dir(path), filepath.Base(path), `{"parentUuid":null,"type":"assistant","message":{"content":"done"}}`+"\n"+strings.Join(lines, "\n")+"\n")
	return path
}

func TestTheScanReportsOnlyIdleSessionsWhoseRemoteControlTheAppEnded(t *testing.T) {
	f := newFixture(t)
	idle, busy := `"kind":"interactive","status":"idle","bridgeSessionId":null`, `"kind":"interactive","status":"busy","bridgeSessionId":null`
	carriedOn := `{"parentUuid":"p","type":"user","message":{"role":"user","content":"carry on here"}}`
	sessions := []struct {
		name, registry string
		transcript     []string
		reported       bool
	}{
		{"archived", idle, []string{archivedEntry, afterRemoteControl}, true},
		{"deleted", idle, []string{disconnected("the server no longer reports this session — it may have been deleted from another device or app (code 4090)")}, true},
		{"dropped", idle, []string{droppedEntry, afterRemoteControl}, false},
		{"busy", busy, []string{archivedEntry}, false},
		{"continued", idle, []string{archivedEntry, carriedOn}, false},
	}
	id := func(i int) string { return fmt.Sprintf("0f0f0f0f-1111-2222-3333-%012d", i) }
	for i, s := range sessions {
		f.claudeSession(f.home, f.sleeper(), id(i), "/srv/"+s.name, s.registry, s.transcript...)
	}
	reported := map[string]bool{}
	for _, line := range sessionsOnce(t, f.machine(), newWatcher("box", "", nil, log.New(io.Discard, "", 0), "")) {
		if entry, ok := strings.CutPrefix(line, "archived "); ok {
			s, err := claude.H.Decode([]byte(entry))
			if err != nil {
				t.Fatalf("unreadable report %q: %v", line, err)
			}
			reported[s.ID] = true
		}
	}
	for i, s := range sessions {
		if reported[id(i)] != s.reported {
			t.Errorf("the %s session reported as archived = %v, want %v", s.name, reported[id(i)], s.reported)
		}
	}
}

func TestTheWatcherEndsASessionArchivedInTheAppOnceItIsIdleAndClosesItsTab(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	r := f.remoteHost()
	type session struct {
		id, folder string
		pid        int
		tab        sh.Tab
	}
	claude := `echo $$ > "$0"; trap "kill \$!; exit" TERM; sleep 60 & wait; : claude`
	idle := `"kind":"interactive","status":"idle","bridgeSessionId":null`
	start := func(n int, program, registry string, transcript ...string) session {
		t.Helper()
		s := session{id: fmt.Sprintf("%08d-1111-2222-3333-555555555555", n), folder: fmt.Sprint("/srv/s", n)}
		started := filepath.Join(t.TempDir(), "pid")
		var err error
		s.tab, err = sh.Rex{Machine: r}.Start("work", s.folder, t.TempDir(), []string{"sh", "-c", `sh -c "$1" "$0"; sleep 60`, started, program}, false)
		must(t, err)
		must(t, recordTab(r, s.id, s.tab))
		if !waitForFile(t, started, 10*time.Second) {
			t.Fatal("the session process never started")
		}
		data, _ := os.ReadFile(started)
		s.pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		f.claudeSession(server, s.pid, s.id, s.folder, registry, transcript...)
		return s
	}
	archived := start(1, claude, idle, archivedEntry, afterRemoteControl)
	busy := start(2, claude, `"kind":"interactive","status":"busy","bridgeSessionId":null`, archivedEntry)
	var logs logged
	f.follow(newWatcher("server", "", r, log.New(&logs, "", 0), ""), "")
	runs := func(s session) bool { return alive(s.pid) }
	tabbed := func(s session) bool {
		_, err := f.rexFake().window(s.tab.Session, s.tab.Window)
		return f.read(filepath.Join(server, ".magi", "tabs"), s.id) != "<missing>" || err == nil
	}
	ended := func(s session) {
		t.Helper()
		said := fmt.Sprintf("ended session %s:", store.ShortID(s.id))
		if !eventually(15*time.Second, func() bool { return !runs(s) && !tabbed(s) && strings.Contains(logs.String(), said) }) {
			t.Fatalf("session %s, archived and idle, still runs (%v), keeps its tab or wasn't logged as ended; the watcher logged %q", s.folder, runs(s), logs.String())
		}
	}
	ended(archived)
	if !runs(busy) {
		t.Fatal("the watcher stopped a busy session")
	}
	f.claudeSession(server, busy.pid, busy.id, busy.folder, idle, archivedEntry)
	ended(busy)
	line := "server: ended session %s: it was archived in the Claude app and idle\n"
	if got, want := logs.String(), fmt.Sprintf(line+line, store.ShortID(archived.id), store.ShortID(busy.id)); got != want {
		t.Errorf("the watcher logged %q, want %q", got, want)
	}
}

func TestAZombieSessionIsNotListed(t *testing.T) {
	f := newFixture(t)
	parent := exec.Command("sh", "-c", `true & echo $!; exec sleep 60`)
	parent.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := parent.StdoutPipe()
	must(t, err)
	must(t, parent.Start())
	t.Cleanup(func() { syscall.Kill(-parent.Process.Pid, syscall.SIGKILL); parent.Wait() })
	var zombie int
	if _, err := fmt.Fscan(stdout, &zombie); err != nil {
		t.Fatal(err)
	}
	if !eventually(5*time.Second, func() bool { return !alive(zombie) }) {
		t.Fatal("the child never became a zombie")
	}
	f.register(f.home, zombie, `"sessionId":"0f0f0f0f-1111-2222-3333-555555555570","cwd":"/srv","status":"idle"`)
	sessionsOnce(t, f.machine(), newWatcher("box", "", nil, log.New(io.Discard, "", 0), ""))
	if s := readLive(t, "box").Sessions; len(s) != 0 {
		t.Errorf("live sessions = %+v, want none for a process that exited unreaped", s)
	}
}

func TestTheWatcherKeepsACodexHandBackRequestOnlyWhileTheThreadIsHeldAndLeavesAnUnknownAgentsAlone(t *testing.T) {
	f := newFixture(t)
	held, quit, unknown := "01a24d85-2721-7c92-886e-359cffbaaa55", "01a24d85-2721-7c92-886e-359cffbaaa56", "01a24d85-2721-7c92-886e-359cffbaaa57"
	f.codexThread(f.home, held, f.local, true)
	f.codexThread(f.home, quit, f.local, false)
	for _, id := range []string{held, quit} {
		must(t, writeWanted(id, wanted{To: "laptop", Harness: "codex"}))
	}
	must(t, writeWanted(unknown, wanted{To: "laptop", Harness: "gemini"}))
	cmd := f.machine().Command(watchScript, testWatchArgs("laptop", "{}")...)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	var heard []string
	for s := bufio.NewScanner(stdout); s.Scan() && !strings.HasPrefix(s.Text(), "sessions"); {
		heard = append(heard, s.Text())
	}
	if !slices.Contains(heard, held) || slices.Contains(heard, quit) {
		t.Errorf("the watcher asked to take back %q, want only the held thread %s", heard, held)
	}
	if path, _ := store.SessionPath("wanted", quit, ".json"); f.read(filepath.Dir(path), filepath.Base(path)) != "<missing>" {
		t.Error("the request of a thread nothing holds was kept")
	}
	if path, _ := store.SessionPath("wanted", unknown, ".json"); f.read(filepath.Dir(path), filepath.Base(path)) == "<missing>" {
		t.Error("the request for a session of an agent this watcher doesn't know was removed")
	}
}

func testWatchArgs(name, copies string) []string {
	args := []string{name, copies}
	for _, h := range harnesses {
		args = append(args, h.Name(), h.Name())
	}
	return args
}

func TestTheWatcherSkipsARegistryFileWhosePidAnotherProcessNowHas(t *testing.T) {
	f := newFixture(t)
	live, stale := sleeping(t), sleeping(t)
	f.register(f.home, live, `"sessionId":"0f0f0f0f-1111-2222-3333-555555555561","cwd":"/srv","status":"idle"`)
	f.register(f.home, stale, `"sessionId":"0f0f0f0f-1111-2222-3333-555555555562","cwd":"/srv","status":"idle","procStart":"Mon Jan  1 00:00:00 2001"`)
	heard := strings.Join(sessionsOnce(t, f.machine(), newWatcher("here", "", nil, log.New(io.Discard, "", 0), "")), "\n")
	if !strings.Contains(heard, "555555555561") || strings.Contains(heard, "555555555562") {
		t.Errorf("the watcher heard\n%s\nwant the live session and not the one whose pid another process now has", heard)
	}
}

func TestAMachineThatStaysDownIsLoggedOnceAndItsLiveFileSaysWhy(t *testing.T) {
	newFixture(t)
	var out logged
	w := newWatcher("server", "me@server", nil, log.New(&out, "", 0), "")
	third := make(chan struct{})
	tries := 0
	go watchHost(w, "me", func() (sh.Machine, error) {
		if tries++; tries == 3 {
			close(third)
			select {}
		}
		return nil, errors.New("ssh: connect to host server port 22: Operation timed out")
	})
	select {
	case <-third:
	case <-time.After(10 * time.Second):
		t.Fatal("the watcher stopped trying to reach the machine")
	}
	if n := strings.Count(out.String(), "watching stopped"); n != 1 {
		t.Errorf("two failed tries logged %d times:\n%s", n, out.String())
	}
	if live := readLive(t, "server"); live.Answering || !strings.Contains(live.Unreachable, "Operation timed out") || time.Since(live.Tried) > 5*time.Second {
		t.Errorf("the live file doesn't say why server is down, or when: %+v", live)
	}
}
