//go:build contract

package main

import "testing"

func runIsolated(m *testing.M) int {
	return m.Run()
}
