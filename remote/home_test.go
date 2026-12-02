//go:build !contract

package main

import (
	"os"
	"testing"
)

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "magi-test-home")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	os.Setenv("HOME", home)
	return m.Run()
}
