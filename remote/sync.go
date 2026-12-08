package main

import (
	"errors"
	"fmt"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func sourceWorkspace(m sh.Machine, machine, cwd string, secrets, exclude []string) (Workspace, error) {
	ws, err := readWorkspace(m, cwd, secrets, exclude)
	if err == nil && ws.Git == nil && (ws.Root == m.Home() || ws.Root == "/") {
		err = fmt.Errorf("%s on %s is a whole home folder, not a project; start the session in the project's folder to move it", ws.Root, machine)
	}
	return ws, err
}

func syncProject(from, to sh.Machine, ws Workspace, where Placement, exclude []string, syncRepo func() error) error {
	if ws.Git == nil {
		if where.NewFolder != "" {
			if err := claimNewFolder(to, where.NewFolder); err != nil {
				return err
			}
		}
		return errors.Join(mirrorFolder(from, ws.Root, to, where.Root, exclude), registerFolder(to, where.Root, exclude))
	}
	if where.NewFolder != "" {
		if err := createClone(to, where.NewFolder, ws.Git.Origin); err != nil {
			return err
		}
	} else if err := checkoutAccepts(to, where.Root, ws); err != nil {
		return err
	}
	return syncRepo()
}

func ourFolderUnchanged(m sh.Machine, dir string, exclude []string) error {
	f, err := folderState(m, dir)
	if err != nil {
		return err
	}
	return folderUnchanged(m, dir, f.Recorded, exclude)
}

func settle(source sh.Machine, ws Workspace, exclude []string) error {
	if ws.Git != nil {
		return park(source, ws.Root, ws)
	}
	return registerFolder(source, ws.Root, exclude)
}
