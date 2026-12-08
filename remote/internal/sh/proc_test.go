package sh

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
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
