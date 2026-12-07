package main

import (
	"context"
	"fmt"
	"os"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "dev"

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) >= 3 && args[0] == "arm":
		err = armCommand(args[1], args[2], args[3:], os.Stdin, os.Stdout)
	case len(args) == 8 && args[0] == "retire":
		err = retireCommand(args[1:])
	case len(args) == 1 && args[0] == "watch":
		err = watch()
	case len(args) == 2 && args[0] == "hook" && args[1] == "stop":
		err = stopHook(os.Stdin, os.Stdout)
	case len(args) == 2 && args[0] == "hook" && args[1] == "start":
		err = startHook(os.Stdin)
	case len(args) == 2 && args[0] == "hook" && args[1] == "prompt":
		err = promptHook(os.Stdin, os.Stdout)
	case len(args) == 3 && args[0] == "forwards" && args[1] == "close":
		err = closeLocalForwards(args[2])
	case len(args) == 3 && args[0] == "forwards" && args[1] == "follow":
		err = followForwards(args[2])
	case len(args) == 1 && args[0] == "mcp":
		err = serveMCP(context.Background(), &mcp.StdioTransport{}, claude.H)
	case len(args) == 3 && args[0] == "mcp" && args[1] == "--harness":
		agent, unknown := clientNamed(args[2])
		if unknown != nil {
			fmt.Fprintln(os.Stderr, "magi:", unknown)
			os.Exit(2)
		}
		err = serveMCP(context.Background(), &mcp.StdioTransport{}, agent)
	case len(args) == 2 && args[0] == "wait":
		var text string
		if text, err = waitSession(args[1], waitEvery); err == nil {
			fmt.Println(text)
		}
	case len(args) == 3 && args[0] == "tasks" && args[1] == "wait":
		var r *taskReport
		if r, err = waitTask(args[2], waitEvery); err == nil {
			fmt.Print(describeReport(r))
		}
	case len(args) == 2 && args[0] == "install":
		err = installHere(args[1], os.Stdout)
	case len(args) == 1 && args[0] == "version":
		fmt.Println("magi", version)
	default:
		fmt.Fprintln(os.Stderr, "magi runs inside Claude Code and Codex; ask your agent for what you need. To set magi up in Codex on this machine, run magi install codex")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "magi:", err)
		os.Exit(1)
	}
}
