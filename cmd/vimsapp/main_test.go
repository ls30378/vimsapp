package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveOnceCarriesTheOldFolderOver(t *testing.T) {
	base := t.TempDir()
	from, to := filepath.Join(base, oldName), filepath.Join(base, "vimsapp")
	if err := os.MkdirAll(from, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"session.db", oldName + ".log"} {
		if err := os.WriteFile(filepath.Join(from, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveOnce(from, to); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"session.db", "vimsapp.log"} {
		if _, err := os.Stat(filepath.Join(to, f)); err != nil {
			t.Fatalf("%s not carried over: %v", f, err)
		}
	}
	if _, err := os.Stat(from); !os.IsNotExist(err) {
		t.Fatal("the old folder should be gone")
	}
}

func TestMoveOnceNeverOverwrites(t *testing.T) {
	base := t.TempDir()
	from, to := filepath.Join(base, oldName), filepath.Join(base, "vimsapp")
	for _, d := range []string{from, to} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(to, "session.db"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := moveOnce(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "session.db")); string(b) != "new" {
		t.Fatal("an existing vimsapp folder must be left alone")
	}
	if _, err := os.Stat(from); err != nil {
		t.Fatal("the old folder should stay when nothing was moved")
	}
}

func TestMoveOnceWithNothingToMove(t *testing.T) {
	base := t.TempDir()
	if err := moveOnce(filepath.Join(base, oldName), filepath.Join(base, "vimsapp")); err != nil {
		t.Fatal(err)
	}
}
