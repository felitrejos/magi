package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func readsAsWritten[T any](t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	written, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var read, wrote map[string]any
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(written, &wrote); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, wrote) {
		t.Errorf("%s reads\n%s\nand the watcher writes\n%s", filepath.Base(path), data, written)
	}
}

func TestTheLiveFileUsesTheKeysTheAppReads(t *testing.T) {
	paths, err := filepath.Glob("../mac/MagiTests/Fixtures/live/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("the app's live fixtures are missing: %v", err)
	}
	for _, path := range paths {
		readsAsWritten[liveMachine](t, path)
	}
}

func TestTheMovesFileUsesTheKeysTheAppReads(t *testing.T) {
	readsAsWritten[appMoves](t, "../mac/MagiTests/Fixtures/moves.json")
}

func TestTheMachinesFileUsesTheKeysTheAppReads(t *testing.T) {
	readsAsWritten[appMachines](t, "../mac/MagiTests/Fixtures/machines.json")
}
