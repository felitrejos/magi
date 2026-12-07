package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

func NewSessionID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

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
