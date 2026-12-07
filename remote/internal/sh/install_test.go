package sh

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMagisOwnCopyOfThePluginLauncherIsTheSame(t *testing.T) {
	plugin, err := os.ReadFile(filepath.Join("..", "..", "..", "plugin", "bin", "magi"))
	if err != nil {
		t.Fatal(err)
	}
	if string(plugin) != launcherScript {
		t.Error("internal/sh/scripts/launcher.sh differs from plugin/bin/magi; copy plugin/bin/magi over it")
	}
}
