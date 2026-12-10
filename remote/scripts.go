package main

import (
	_ "embed"
	"strings"

	"github.com/felitrejos/magi/remote/internal/sh"
)

var (
	//go:embed scripts/inspect.sh
	inspectScript string
	//go:embed scripts/secrets.sh
	secretsScript string
	//go:embed scripts/checkout.sh
	checkoutScript string
	//go:embed scripts/gitlinks.sh
	gitlinksScript string
	//go:embed scripts/submodule.sh
	submoduleScript string
	//go:embed scripts/lfs.sh
	lfsScript string
	//go:embed scripts/folder.sh
	folderScript string
	//go:embed scripts/clones.sh
	clonesScript string
	//go:embed scripts/hosts.sh
	hostsScript string
	//go:embed scripts/retire.sh
	retireScript string
	//go:embed scripts/project.sh
	projectScript string
	//go:embed scripts/task.sh
	taskBody string
	//go:embed scripts/load.sh
	loadScript string
	//go:embed scripts/watch.sh
	watchBody string
	//go:embed scripts/machine.sh
	machineScript string
	//go:embed scripts/platform.sh
	platformBody string
	//go:embed scripts/forwards.sh
	closeForwardsScript string
	//go:embed scripts/pack.sh
	packScript string
	//go:embed scripts/unpack.sh
	unpackScript string

	taskScript     = sh.ProcScript + loadScript + taskBody
	platformScript = loadScript + platformBody
	watchScript    = assembleWatch()
)

func assembleWatch() string {
	var b strings.Builder
	b.WriteString(sh.ProcScript)
	for _, h := range harnesses {
		b.WriteString(h.WatchScript())
	}
	b.WriteString(loadScript + machineScript + watchBody)
	return b.String()
}

func watchArgs(name, copies string, m sh.Machine) []string {
	args := []string{name, copies}
	for _, h := range harnesses {
		args = append(args, h.Name(), m.Program(h.Name()))
	}
	return args
}
