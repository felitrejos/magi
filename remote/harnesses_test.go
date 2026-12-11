package main

import (
	"testing"
)

func TestEveryAgentMagiKnowsHasAConfigKeyAndATestedRange(t *testing.T) {
	tested, err := parseTested(builtinTested)
	must(t, err)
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
