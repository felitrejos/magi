package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
)

func TestOnlyTestedVersionsAreAccepted(t *testing.T) {
	r := testedRange{Min: "2.1.300", Max: "2.1.327", Broken: []string{"2.1.310"}}
	for version, want := range map[string]string{
		"2.1.300": "",
		"2.1.327": "",
		"2.1.299": "older than magi supports",
		"2.1.310": "homelab has Claude Code 2.1.310, which fails magi's tests",
		"2.1.328": "homelab has Claude Code 2.1.328, which hasn't passed magi's nightly tests yet (tested up to 2.1.327)",
		"":        "couldn't read",
	} {
		err := r.refuse("Claude Code", "homelab", version)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("version %q: err = %v, want %q", version, err, want)
		}
	}
}

func TestTheTestedListIsFetchedAndTheBuiltInOneServesOffline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	url := testedURL
	t.Cleanup(func() { testedURL = url })

	testedURL = server.URL + "/missing"
	got, err := loadTested()
	builtin, _ := parseTested(builtinTested)
	if err != nil || got["claude"].Max != builtin["claude"].Max {
		t.Fatalf("offline: %+v, %v; want the built-in list", got, err)
	}

	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"claude":{"min":"2.1.300","max":"2.1.400"}}`))
	})
	testedURL = server.URL
	if got, err = loadTested(); err != nil || got["claude"].Max != "2.1.400" {
		t.Errorf("online: %+v, %v", got, err)
	}
}

func TestAnUntestedClaudeCodeFailsSetupAndAnUntestedCodexOnlyWarns(t *testing.T) {
	r := testedRange{Min: "0.174.0", Max: "0.174.9"}
	for h, want := range map[harness.Agent]string{
		claude.H: "  ✗ server has Claude Code 0.175.0, which hasn't passed",
		codex.H:  "  ! Codex 0.175.0 on server isn't a version magi was tested with\n      magi still shows its sessions and delegates to it, but doesn't move them until then\n",
	} {
		var out strings.Builder
		c := checks{out: &out, unmoved: map[string]bool{}}
		c.tested(r, h, "server", "0.175.0")
		if !strings.HasPrefix(out.String(), want) || (c.failed > 0) != (h == claude.H) || c.unmoved[h.Name()] != (h == codex.H) {
			t.Errorf("%s: checks said %q with %d failed and unmoved %v, want %q", h.Product(), out.String(), c.failed, c.unmoved, want)
		}
	}
}
