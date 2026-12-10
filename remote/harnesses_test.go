package main

import (
	"slices"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
)

func TestEveryAgentMagiKnowsHasAConfigKeyAndATestedRange(t *testing.T) {
	tested, err := parseTested(builtinTested)
	if err != nil {
		t.Fatal(err)
	}
	programs := Host{}.programs()
	for _, h := range harnesses {
		if _, ok := programs[h.Name()]; !ok {
			t.Errorf("the config has no key for %s's program", h.Product())
		}
		if _, ok := tested[h.Name()]; !ok {
			t.Errorf("tested.json has no versions for %s", h.Product())
		}
	}
}

type showOnly struct{ harness.Agent }

func (showOnly) Name() string    { return "stub" }
func (showOnly) Product() string { return "Stub" }

func TestMagiRefusesWhatAnAgentDoesntDo(t *testing.T) {
	was := harnesses
	harnesses = append(slices.Clone(harnesses), showOnly{})
	t.Cleanup(func() { harnesses = was })
	_, move := agentAs[harness.Mover]("stub")
	_, delegate := caller{agent: codex.H}.delegator("stub")
	_, run := agentAs[harness.Client]("stub")
	for _, c := range []struct {
		err  error
		want string
	}{
		{move, "magi doesn't move Stub sessions yet"},
		{delegate, "magi doesn't delegate to Stub yet"},
		{run, "magi doesn't run in Stub yet"},
	} {
		if c.err == nil || c.err.Error() != c.want {
			t.Errorf("got %v, want %q", c.err, c.want)
		}
	}
}
