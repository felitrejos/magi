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

func TestAReleasedAppStillFindsTheKeysItReads(t *testing.T) {
	const fixtures = "../mac/MagiTests/Fixtures"
	released, err := filepath.Glob(fixtures + "/released/live/*.json")
	must(t, err)
	for _, path := range append(released, fixtures+"/released/moves.json", fixtures+"/released/machines.json") {
		file, err := filepath.Rel(fixtures+"/released", path)
		must(t, err)
		var was, is any
		for path, v := range map[string]*any{path: &was, filepath.Join(fixtures, file): &is} {
			data, err := os.ReadFile(path)
			must(t, err)
			must(t, json.Unmarshal(data, v))
		}
		keepsKeys(t, file, was, is)
	}
}

func keepsKeys(t *testing.T, at string, was, is any) {
	t.Helper()
	switch was := was.(type) {
	case map[string]any:
		is, _ := is.(map[string]any)
		for key, v := range was {
			keepsKeys(t, at+"."+key, v, is[key])
		}
	case []any:
		is, _ := is.([]any)
		for i, v := range was {
			if i >= len(is) {
				t.Errorf("%s lost an entry a released app reads", at)
				return
			}
			keepsKeys(t, at, v, is[i])
		}
	default:
		if reflect.TypeOf(was) != reflect.TypeOf(is) {
			t.Errorf("%s was %v and is now %v, so a released app can't read it", at, was, is)
		}
	}
}
