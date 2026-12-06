package main

import (
	"os"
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

// A kitt serve whose binary was rebuilt leaves, so an old one never writes the
// old view over the new one's.
func TestBinaryStampSeesARebuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kitt")
	if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	stamp := stampOf(path)
	if stamp.changed() {
		t.Fatal("unchanged binary reported as changed")
	}
	_ = os.Remove(path)
	if stamp.changed() {
		t.Fatal("a binary gone mid-build reported as changed")
	}
	if err := os.WriteFile(path, []byte("newer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !stamp.changed() {
		t.Fatal("a rebuilt binary not seen")
	}
	if (binaryStamp{}).changed() {
		t.Fatal("no stamp reported as changed")
	}
}
