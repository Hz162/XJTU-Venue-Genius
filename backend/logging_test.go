package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingLogWriterRotatesOnWindowsAndPreservesBackup(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "xjtu-venue-genius.log")

	w, err := newRotatingLogWriter(logPath, 64)
	if err != nil {
		t.Fatalf("newRotatingLogWriter: %v", err)
	}
	defer w.Close()

	line1 := strings.Repeat("A", 40) + "\n"
	line2 := strings.Repeat("B", 40) + "\n"
	if _, err := w.Write([]byte(line1)); err != nil {
		t.Fatalf("write 1: %v", err)
	}
	if _, err := w.Write([]byte(line2)); err != nil {
		t.Fatalf("write 2: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	cur, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read current log: %v", err)
	}
	bak, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("read backup log: %v", err)
	}
	if string(bak) != line1 {
		t.Fatalf("backup = %q, want %q", string(bak), line1)
	}
	if string(cur) != line2 {
		t.Fatalf("current = %q, want %q", string(cur), line2)
	}
}
