package sh

import _ "embed"

var (
	//go:embed scripts/transfer.sh
	transferScript string
	//go:embed scripts/edit.sh
	editScript string
	// ProcScript defines the shell functions that look at processes on
	// any machine: started, alive, living, same, args_of, env_of,
	// rex_block, pgid_of, children_of, stdin_of, resumers, processes,
	// lock_holders, wait_while and end. lock_holders DIR prints "ID PID"
	// for each process holding a lock on DIR/ID.lock, where ID is a
	// session id (on macOS, through lsof, each process that has it open). wait_while N CMD... runs CMD until it fails, for
	// at most N seconds.
	// resumers prints the processes whose program name matches the ERE $1
	// and whose command line contains $2. env_of prints a variable from the
	// environment a process started with, for a value without spaces, and
	// rex_block the Rex pane a process runs in; pgid_of prints a process's
	// group, children_of the processes it started, and stdin_of what its
	// standard input is open on. Scripts that need them start with it.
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
