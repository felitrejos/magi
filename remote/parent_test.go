package main

import "testing"

func TestWorkSentFromAnUnnamedOrUnknownSessionFallsBack(t *testing.T) {
	f := newFixture(t)
	pid := sleeping(t)
	f.register(f.home, pid, `"sessionId":"07f37932"`)
	if unnamed, err := delegatorLabel(pid, "stampr"); err != nil || unnamed != f.machine().Name()+" ← stampr" {
		t.Fatal(unnamed, err)
	}
	for _, pid := range []int{0, sleeping(t)} {
		if none, err := delegatorLabel(pid, "stampr"); none != "" || err != nil {
			t.Fatal(pid, none, err)
		}
	}
}
