package sh

import _ "embed"

var (
	//go:embed scripts/transfer.sh
	transferScript string
	// ProcScript defines the shell functions that look at processes on
	// any machine: started, alive, same, args_of, processes and end.
	// Scripts that need them start with it.
	//go:embed scripts/launcher.sh
	launcherScript string
	//go:embed scripts/install.sh
	installScript string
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
