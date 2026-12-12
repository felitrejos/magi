package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAProjectsGroupIsItsFolderUnderARootOrElseItsParent(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/me/developer/acme/api-server": "acme",
		"/home/me/developer/notes":           "notes",
		"/srv/other/thing":                   "other",
	} {
		if got := groupOf(dir, []string{"~/Missing", "~/developer"}, "/home/me"); got != want {
			t.Errorf("groupOf(%s) = %q, want %q", dir, got, want)
		}
	}
}

func TestHostsWrittenWithDottedKeysOrAddedLaterKeepTheirPlace(t *testing.T) {
	f := newFixture(t)
	f.config(`hosts.box.claude = "claude"
hosts.box.roots = ["~/d"]

[hosts.lab]
claude = "/opt/claude"
roots = ["~/d"]
`)
	cfg, path, err := loadConfig()
	must(t, err)
	if got := strings.Join(cfg.Order, "|"); got != "box|lab" {
		t.Fatalf("order = %s", got)
	}
	cfg.Order = append(cfg.Order, "new")
	cfg.Hosts["new"] = Host{SSH: "new", Claude: "claude", Roots: []string{"~/d"}, MinFreeMemory: "2G"}
	must(t, writeConfig(path, cfg))
	again, _, err := loadConfig()
	if err != nil {
		t.Fatalf("rewritten config doesn't load: %v\n%s", err, f.read(filepath.Dir(path), "config.toml"))
	}
	if got := strings.Join(again.Order, "|"); got != "box|lab|new" || again.Hosts["lab"].Claude != "/opt/claude" || again.Hosts["new"].MinFreeMemory != "2G" {
		t.Errorf("after rewriting: order %s, hosts %+v", got, again.Hosts)
	}
	if written := f.read(filepath.Dir(path), "config.toml"); strings.Contains(written, "ssh") {
		t.Errorf("the config keeps an ssh destination, which comes from Rex:\n%s", written)
	}
}

func TestHostNamesThatArentFileNamesAndSSHOptionsAreRefused(t *testing.T) {
	f := newFixture(t)
	f.config("[hosts.\"../up\"]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	if text, failed := f.call("machines", nil); !failed || !strings.Contains(text, "isn't a machine name") {
		t.Errorf("machines with a host called ../up:\n%s", text)
	}
	f.config("")
	if text, _ := f.call("setup_machine", map[string]any{"host": "box", "ssh": "-oProxyCommand=true"}); !strings.Contains(text, "ssh destination") {
		t.Errorf("setup_machine with an ssh option:\n%s", text)
	}
	f.rexHost("box", "ssh://[-oProxyCommand=true]")
	f.config("[hosts.box]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	if text, _ := f.call("sessions", nil); !strings.Contains(text, "ssh destination") {
		t.Errorf("sessions with a Rex host whose ssh endpoint is an ssh option:\n%s", text)
	}
}

func TestAHandWrittenConfigGetsTheDefaultExcludeAndSecrets(t *testing.T) {
	f := newFixture(t)
	f.rexHost("own", "ssh://own")
	f.config("[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n\n[hosts.own]\nclaude = \"claude\"\nroots = [\"~/developer\"]\nsecrets = [\"*.pem\"]\n")
	host, err := loadHost("server")
	if err != nil || strings.Join(host.Exclude, " ") != "node_modules .venv dist build target" || strings.Join(host.Secrets, " ") != ".env .env.*" {
		t.Errorf("server = %+v, %v", host, err)
	}
	if own, err := loadHost("own"); err != nil || strings.Join(own.Secrets, " ") != "*.pem" {
		t.Errorf("own = %+v, %v", own, err)
	}
}
