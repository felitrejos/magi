package store

import (
	"crypto/rand"
	"encoding/hex"
)

func NewTaskID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func ShortID(id string) string {
	if SessionIDPattern.MatchString(id) && id[14] == '7' {
		return id[len(id)-8:]
	}
	return id[:min(8, len(id))]
}
