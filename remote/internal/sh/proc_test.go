package sh

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if lock := os.Getenv("MAGI_PROC_TEST_LOCK"); lock != "" {
		held, err := os.Open(lock)
		if err == nil {
			err = syscall.Flock(int(held.Fd()), syscall.LOCK_EX)
		}
		if err == nil {
			_, err = os.Open(os.Getenv("MAGI_PROC_TEST_OPEN"))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		return
	}
	if os.Getenv("MAGI_PROC_TEST") != "" {
		time.Sleep(30 * time.Second)
		return
	}
	os.Exit(m.Run())
}

func TestProcessesListsAProcessWithALineBreakInItsArgumentsOnOneLine(t *testing.T) {
	mark := "magi-proc-test-" + strconv.Itoa(os.Getpid())
	child := exec.Command("sh", "-c", "sleep 30; :", "sh", "first\n2 codex resume "+mark)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { child.Process.Kill(); child.Wait() })

	out, err := exec.Command("sh", "-c", ProcScript+"\nprocesses").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(child.Process.Pid)
	var lines []string
	for line := range strings.Lines(string(out)) {
		if !regexp.MustCompile(`^ *[0-9]+ `).MatchString(line) {
			t.Errorf("processes printed %q, which doesn't start with a pid", line)
		}
		if strings.Contains(line, mark) {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || strings.Fields(lines[0])[0] != pid {
		t.Errorf("the child's arguments are on lines %q, want one line starting with pid %s", lines, pid)
	}
}

func TestEnvOfReadsAVariableFromTheEnvironmentAProcessStartedWith(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), "MAGI_PROC_TEST=block:01a2557d-5de7-77ef-b8f6-9a6f81e9a8b3")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { child.Process.Kill(); child.Wait() })
	pid := strconv.Itoa(child.Process.Pid)
	for name, want := range map[string]string{"MAGI_PROC_TEST": "block:01a2557d-5de7-77ef-b8f6-9a6f81e9a8b3", "MAGI_PROC": "", "MAGI_PROC_TEST_UNSET": ""} {
		out, err := exec.Command("sh", "-c", ProcScript+"\nenv_of "+pid+" "+name).Output()
		if err != nil || strings.TrimSuffix(string(out), "\n") != want {
			t.Errorf("env_of %s gave %q, %v, want %q", name, out, err, want)
		}
	}
}

func TestLockHoldersNamesTheHolderWhileOtherProcessesTakeAndReleaseLocks(t *testing.T) {
	dir := t.TempDir()
	held, open := filepath.Join(dir, "held.lock"), filepath.Join(dir, "open.lock")
	for _, file := range []string{held, open} {
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	holder := exec.Command(self)
	holder.Env = append(os.Environ(), "MAGI_PROC_TEST_LOCK="+held, "MAGI_PROC_TEST_OPEN="+open)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Process.Kill(); holder.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("the holder didn't take its lock: %q, %v", line, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	var churn sync.WaitGroup
	t.Cleanup(func() { stop(); churn.Wait() })
	for i := range 300 {
		lock, err := os.Create(filepath.Join(dir, strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		churn.Go(func() {
			defer lock.Close()
			for ctx.Err() == nil {
				syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
				syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
			}
		})
	}
	pid := strconv.Itoa(holder.Process.Pid)
	want := []string{pid + " held.lock"}
	if runtime.GOOS == "darwin" {
		want = []string{pid + " held.lock", pid + " open.lock"}
	}
	for range 30 {
		out, err := exec.Command("sh", "-c", ProcScript+"\nlock_holders \"$@\"", "sh", held, open).Output()
		var got []string
		for line := range strings.Lines(string(out)) {
			if pid, file, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				got = append(got, pid+" "+filepath.Base(file))
			}
		}
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("lock_holders gave %q, %v, want %q", got, err, want)
		}
	}
}
