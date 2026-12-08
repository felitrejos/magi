package sh

import _ "embed"

var (
	//go:embed scripts/transfer.sh
	transferScript string
	//go:embed scripts/launcher.sh
	launcherScript string
	//go:embed scripts/install.sh
	installScript string
	// ProcScript defines the shell functions that look at processes on
	// any machine: started, alive, same, args_of, env_of, pgid_of,
	// children_of, stdin_of, resumers, processes and end. resumers prints
	// the processes whose program name matches the ERE $1 and whose
	// command line contains $2. env_of prints a variable
	// from the environment a process started with, for a value without
	// spaces; pgid_of prints a process's group, children_of the processes
	// it started, and stdin_of what its standard input is open on. Scripts
	// that need them start with it.
	//
	//go:embed scripts/proc.sh
	ProcScript string
	//go:embed rex/lib.lua
	luaLib string
	//go:embed rex/start.lua
	luaStart string
	//go:embed rex/split.lua
	luaSplit string
	//go:embed rex/show.lua
	luaShow string
	//go:embed rex/stop.lua
	luaStop string
	//go:embed rex/discard.lua
	luaDiscard string
	//go:embed rex/versions.lua
	luaVersions string

	DiscardScript = luaLib + luaDiscard

	luaScripts = map[string]string{
		"start":    luaLib + luaStart,
		"split":    luaLib + luaSplit,
		"show":     luaLib + luaShow,
		"stop":     luaLib + luaStop + luaDiscard,
		"discard":  DiscardScript,
		"versions": luaLib + luaVersions,
	}
)
