package main

import (
	"path/filepath"
	"testing"
)

// Two kitt serve started at once must not both serve: the second one's lock fails.
func TestServeLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serve.lock")
	release, err := holdLock(path)
	if err != nil {
		t.Fatalf("the first lock: %v", err)
	}
	if again, err := holdLock(path); err == nil {
		again()
		t.Fatal("a second lock on the same file succeeded")
	}
	release()
	again, err := holdLock(path)
	if err != nil {
		t.Fatalf("the lock after release: %v", err)
	}
	again()
}
