package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/antigravity"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

type Config struct {
	LocalRoots []string         `toml:"local_roots"`
	Exclude    []string         `toml:"exclude"`
	Hosts      map[string]Host  `toml:"hosts"`
	Order      []string         `toml:"-"`
	Unusable   map[string]error `toml:"-"`
}

type Host struct {
	SSH           string   `toml:"-"`
	Claude        string   `toml:"claude,omitempty"`
	Codex         string   `toml:"codex,omitempty"`
	Agy           string   `toml:"agy,omitempty"`
	Roots         []string `toml:"roots"`
	Secrets       []string `toml:"secrets"`
	MaxAgents     int      `toml:"max_agents,omitempty"`
	MinFreeMemory string   `toml:"min_free_memory,omitempty"`
	QuietHours    string   `toml:"quiet_hours,omitempty"`
	ForwardAgent  bool     `toml:"forward_ssh_agent,omitempty"`
	LocalRoots    []string `toml:"-"`
	Exclude       []string `toml:"-"`
}

func configPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "magi", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "magi", "config.toml"), nil
}

func (h *Host) programFields() map[string]*string {
	return map[string]*string{claude.H.Name(): &h.Claude, codex.H.Name(): &h.Codex, antigravity.H.Name(): &h.Agy}
}

func (h Host) programs() map[string]string {
	programs := map[string]string{}
	for name, p := range h.programFields() {
		programs[name] = *p
	}
	return programs
}

func (h Host) hasAgent() bool {
	for _, p := range h.programFields() {
		if *p != "" {
			return true
		}
	}
	return false
}

func newRemote(ctx context.Context, h Host) (*sh.Remote, error) {
	return sh.NewRemote(ctx, h.SSH, h.programs())
}

var errNoHost = errors.New("isn't a machine magi can reach")

func loadHost(name string) (Host, error) {
	cfg, path, err := loadMachines()
	if err != nil {
		return Host{}, err
	}
	return cfg.machine(name, path)
}

func (c Config) machine(name, path string) (Host, error) {
	if err := c.Unusable[name]; err != nil {
		return Host{}, err
	}
	if !slices.Contains(c.Order, name) {
		names := slices.Sorted(maps.Keys(c.Hosts))
		return Host{}, fmt.Errorf("%s %w: it isn't in %s; configured hosts: %s", name, errNoHost, path, strings.Join(names, ", "))
	}
	return c.Hosts[name], nil
}

func loadMachines() (Config, string, error) {
	cfg, path, err := loadConfig()
	if err != nil || len(cfg.Order) == 0 {
		return cfg, path, err
	}
	hosts, err := rexHosts()
	order := cfg.Order
	cfg.Order, cfg.Unusable = nil, map[string]error{}
	for _, name := range order {
		h, resolved := cfg.resolve(name, hosts)
		if resolved = cmp.Or(err, resolved); resolved != nil {
			cfg.Unusable[name] = resolved
			continue
		}
		cfg.Hosts[name] = h
		cfg.Order = append(cfg.Order, name)
	}
	return cfg, path, nil
}

func rexHosts() ([]sh.RexHost, error) {
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return nil, err
	}
	cached, err := store.Dir("rex-hosts.json")
	if err != nil {
		return nil, err
	}
	hosts, err := sh.Rex{Machine: local}.Hosts()
	if err != nil {
		if store.ReadJSON(cached, &hosts) == nil {
			return hosts, nil
		}
		return nil, fmt.Errorf("magi's machines are your Rex hosts, and listing them failed: %w", err)
	}
	return hosts, store.WriteJSONNoSync(cached, hosts)
}

func (c Config) resolve(name string, hosts []sh.RexHost) (Host, error) {
	h := c.host(name)
	var err error
	if h.SSH, err = sshTarget(hosts, name); err != nil {
		return h, err
	}
	return h, h.validate(name)
}

func rexHost(hosts []sh.RexHost, name string) (sh.RexHost, bool) {
	i := slices.IndexFunc(hosts, func(h sh.RexHost) bool { return strings.EqualFold(h.Label, name) })
	if i < 0 {
		return sh.RexHost{}, false
	}
	return hosts[i], true
}

func sshTarget(hosts []sh.RexHost, name string) (string, error) {
	h, ok := rexHost(hosts, name)
	if !ok {
		return "", fmt.Errorf("%s %w: it isn't one of your Rex hosts; setup_machine adds it, given its ssh destination when that isn't %s", name, errNoHost, name)
	}
	for _, e := range h.Endpoints {
		if rest, ok := strings.CutPrefix(e, "ssh://"); ok {
			dest, _, _ := strings.Cut(rest, "/")
			return dest, nil
		}
	}
	return "", fmt.Errorf("%s has no ssh:// endpoint in Rex, only %s, and magi needs one for its copies, git and watcher; add one with rex hosts edit %s, listing each endpoint it has and ssh://USER@HOST", name, strings.Join(h.Endpoints, ", "), name)
}

func (c Config) host(name string) Host {
	h := c.Hosts[name]
	h.LocalRoots, h.Exclude = c.LocalRoots, c.Exclude
	return h.withDefaults()
}

func (h Host) withDefaults() Host {
	if len(h.Secrets) == 0 {
		h.Secrets = []string{".env", ".env.*"}
	}
	if len(h.Exclude) == 0 {
		h.Exclude = []string{"node_modules", ".venv", "dist", "build", "target"}
	}
	return h
}

func (h Host) validate(name string) error {
	missing := func(field string) error {
		return fmt.Errorf("host %q: %s is required", name, field)
	}
	switch {
	case !h.hasAgent():
		return missing(agentList(harness.Agent.Name, "or"))
	case len(h.Roots) == 0:
		return missing("roots")
	}
	for _, root := range h.Roots {
		if !strings.HasPrefix(root, "/") && !strings.HasPrefix(root, "~/") {
			return fmt.Errorf("host %q: roots must start with / or ~/, got %q", name, root)
		}
	}
	if _, err := h.budget(); err != nil {
		return fmt.Errorf("host %q: %w", name, err)
	}
	for _, e := range h.Exclude {
		if e == "" || strings.Contains(e, "/") {
			return fmt.Errorf("exclude: %q isn't a file or folder name; list names such as \"node_modules\", without slashes", e)
		}
	}
	return nil
}

func loadConfig() (Config, string, error) {
	path, err := configPath()
	if err != nil {
		return Config{}, "", err
	}
	var cfg Config
	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return Config{}, path, fmt.Errorf("read %s: %w", path, err)
	}
	for _, key := range md.Keys() {
		if len(key) >= 2 && key[0] == "hosts" && !slices.Contains(cfg.Order, key[1]) {
			cfg.Order = append(cfg.Order, key[1])
		}
	}
	for _, name := range cfg.Order {
		if err := checkHost(name); err != nil {
			return Config{}, path, fmt.Errorf("%s: %w", path, err)
		}
	}
	return cfg, path, nil
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func checkHost(name string) error {
	if !hostName.MatchString(name) {
		return fmt.Errorf("%q isn't a machine name; use letters, digits, dots, dashes and underscores", name)
	}
	return nil
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(name string) string {
	if bareKey.MatchString(name) {
		return name
	}
	return `"` + name + `"`
}

func writeConfig(path string, cfg Config) error {
	var b bytes.Buffer
	enc := toml.NewEncoder(&b)
	err := enc.Encode(struct {
		LocalRoots []string `toml:"local_roots"`
		Exclude    []string `toml:"exclude"`
	}{cfg.LocalRoots, cfg.Exclude})
	for _, name := range cfg.Order {
		if err == nil {
			fmt.Fprintf(&b, "\n[hosts.%s]\n", tomlKey(name))
			err = enc.Encode(cfg.Hosts[name])
		}
	}
	if err != nil {
		return err
	}
	return store.WriteAtomic(path, b.Bytes())
}
