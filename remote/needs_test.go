package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func machineFor(name, os, arch string, cpu float64, tools ...string) fleetMachine {
	return fleetMachine{Name: name, OS: os, Arch: arch, Load: cpu * 8, Cores: 8, Tools: tools}
}

func TestPlacesRankTheMachinesThatCanRunTheWork(t *testing.T) {
	linux := func(name string, cpu float64, tools ...string) *fleetMachine {
		m := machineFor(name, "Ubuntu 26.04", "x86_64", cpu, tools...)
		return &m
	}
	mac := func(cpu float64, tools ...string) *fleetMachine {
		m := machineFor("mac", "macOS 27.2", "aarch64", cpu, tools...)
		return &m
	}
	studio := machineFor("studio", "macOS 27.2", "aarch64", 0.1, "docker")
	for _, c := range []struct {
		name     string
		machines []machineInfo
		here     *fleetMachine
		needs    needsInput
		order    string
		text     string
	}{
		{"a native Linux machine however busy, then containers lightest first", []machineInfo{{Name: "homelab", Fleet: linux("homelab", 0.6, "cargo")}, {Name: "studio", Fleet: &studio}}, mac(0.05, "docker", "cargo"), needsInput{OS: "linux", Arch: "amd64"}, "homelab mac studio", "Suggested: homelab, natively (Ubuntu 26.04 x86_64)"},
		{"work that needs the Mac stays on a Mac", []machineInfo{{Name: "homelab", Fleet: linux("homelab", 0, "docker")}}, mac(0.9, "xcodebuild"), needsInput{OS: "macos", Tools: []string{"xcodebuild"}}, "mac", ""},
		{"a missing tool rules a machine out", []machineInfo{{Name: "homelab", Fleet: linux("homelab", 0, "docker")}}, mac(0.9, "xcodebuild"), needsInput{Tools: []string{"nvidia-smi"}}, "", "No machine can run"},
		{"no room or out of reach", []machineInfo{{Name: "homelab", Fleet: linux("homelab", 0), NoRoom: "2 tasks already"}, {Name: "nas", Fleet: linux("nas", 0), Reachable: errors.New("connection timed out")}}, nil, needsInput{OS: "linux"}, "", ""},
		{"a tool magi doesn't check for rules no machine out", []machineInfo{{Name: "homelab", Fleet: linux("homelab", 0.2, "node")}}, nil, needsInput{OS: "linux", Tools: []string{"node", "pnpm"}}, "homelab", "pnpm isn't checked, so it isn't counted"},
		{"a machine only SSH could read is still ranked", []machineInfo{{Name: "homelab", Fleet: parsePlatform("homelab", "Ubuntu 26.04.1 LTS\nx86_64\npython3 make docker \n")}}, mac(0.1, "docker", "python3"), needsInput{OS: "linux", Tools: []string{"python3"}}, "homelab mac", "homelab: natively (Ubuntu 26.04.1 LTS x86_64), load unknown"},
		{"a known load before an unknown one", []machineInfo{{Name: "homelab", Fleet: parsePlatform("homelab", "Ubuntu 26.04\nx86_64\n\n")}, {Name: "studio", Fleet: linux("studio", 0.4)}}, nil, needsInput{OS: "linux"}, "studio homelab", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			view := fleetView{Machines: c.machines, Here: c.here}
			var order []string
			for _, p := range view.places(c.needs) {
				order = append(order, p.name)
			}
			if got := strings.Join(order, " "); got != c.order {
				t.Errorf("places = %q, want %q", got, c.order)
			}
			text := describePlaces(view, c.needs)
			if !strings.Contains(text, c.text) || c.order != "" && strings.Contains(text, "No machine can run") {
				t.Errorf("described as:\n%s\nwant %q", text, c.text)
			}
		})
	}
}

func TestAMachineWhoseLoadCantBeReadSaysSo(t *testing.T) {
	if got := parsePlatform("homelab", "Ubuntu 26.04\nx86_64\n\n").describe(); got != "its system and tools were read over SSH, but not its load" {
		t.Fatal(got)
	}
}

func TestAMachineReportsItsLoadOverSSH(t *testing.T) {
	m := parsePlatform("homelab", "Ubuntu 26.04\nx86_64\ndocker go\n8\n3.20 2.10 1.00\n16000000000 4000000000\n0 2048 1794928938 normal\n2\n")
	if !m.measured() || m.Cores != 8 || m.Load != 3.2 || m.MemoryUsed != 12e9 || m.Working != 2 {
		t.Fatalf("parsed %+v", m)
	}
	if got := m.describe(); got != "load 3.20 on 8 cores, memory 11.2 GB of 14.9 GB, 2 agent sessions working" {
		t.Errorf("describe = %q", got)
	}
}

const macSysctl = `#!/bin/sh
for name; do
	case $name in
	hw.ncpu) echo 10 ;;
	vm.loadavg) echo '{ 2.56 2.55 2.64 }' ;;
	hw.memsize) echo 17179869184 ;;
	hw.pagesize) echo 16384 ;;
	vm.page_free_count) echo 12520 ;;
	vm.page_pageable_external_count) echo 180728 ;;
	vm.page_purgeable_count) echo 5018 ;;
	vm.swapusage) echo 'total = 2048.00M  used = 1095.06M  free = 952.94M  (encrypted)' ;;
	kern.boottime) echo '{ sec = 1794928938, usec = 329742 } Tue Nov 17 16:22:18 2026' ;;
	kern.memorystatus_vm_pressure_level) echo 2 ;;
	esac
done
`

func TestAMacsAvailableMemoryIsItsFreeCachedAndPurgeablePages(t *testing.T) {
	f := newFixture(t)
	f.tool("uname", "#!/bin/sh\ncase $1 in -s) echo Darwin ;; -m) echo arm64 ;; esac\n")
	f.tool("sw_vers", "#!/bin/sh\necho 27.2\n")
	f.tool("sysctl", macSysctl)
	out, err := sh.Run(f.machine(), platformScript)
	must(t, err)
	m := parsePlatform("mac", string(out))
	if m.OS != "macOS 27.2" || m.Cores != 10 || m.Load != 2.56 {
		t.Fatalf("parsed %+v from %q", m, out)
	}
	if available := m.MemoryTotal - m.MemoryUsed; m.MemoryTotal != 16<<30 || available != (12520+180728+5018)*16384 {
		t.Errorf("total %.0f, available %.0f; want 16 GiB and the free, file-backed and purgeable pages", m.MemoryTotal, available)
	}
}
