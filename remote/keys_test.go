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
	must(t, err)
	var v T
	must(t, json.Unmarshal(data, &v))
	written, err := json.Marshal(v)
	must(t, err)
	var read, wrote map[string]any
	must(t, json.Unmarshal(data, &read))
	must(t, json.Unmarshal(written, &wrote))
	if !reflect.DeepEqual(read, wrote) {
		t.Errorf("%s reads\n%s\nand the watcher writes\n%s", filepath.Base(path), data, written)
	}
}

func TestTheLiveMovesAndMachinesFilesUseTheKeysTheAppReads(t *testing.T) {
	paths, err := filepath.Glob("../mac/MagiTests/Fixtures/live/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("the app's live fixtures are missing: %v", err)
	}
	for _, path := range paths {
		readsAsWritten[liveMachine](t, path)
	}
	readsAsWritten[appMoves](t, "../mac/MagiTests/Fixtures/moves.json")
	readsAsWritten[appMachines](t, "../mac/MagiTests/Fixtures/machines.json")
}
