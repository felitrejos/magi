package sh

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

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
