package main

import (
	"path/filepath"
	"testing"
)

func TestOpenPathRejectsInvalidPaths(t *testing.T) {
	service := NewCollectionService()
	if err := service.OpenPath(" "); err == nil {
		t.Fatal("expected empty path to be rejected")
	}
	if err := service.OpenPath(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected missing path to be rejected")
	}
}
