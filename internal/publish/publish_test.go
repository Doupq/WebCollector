package publish

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFilePublishesAtomicallyWithoutReplacing(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.tmp")
	destination := filepath.Join(root, "result.dat")
	if err := os.WriteFile(source, []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := File(source, destination); err != nil {
		t.Fatalf("File() error = %v", err)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still exists after publication: %v", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "complete" {
		t.Fatalf("published file = %q, error = %v", data, err)
	}

	if err := os.WriteFile(source, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := File(source, destination); !errors.Is(err, os.ErrExist) {
		t.Fatalf("File() overwrite error = %v, want os.ErrExist", err)
	}
	data, err = os.ReadFile(destination)
	if err != nil || string(data) != "complete" {
		t.Fatalf("existing destination changed: %q, error = %v", data, err)
	}
}

func TestDirectoryPublishesAtomicallyWithoutReplacing(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "staging")
	destination := filepath.Join(root, "published")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "index.md"), []byte("complete"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Directory(source, destination); err != nil {
		t.Fatalf("Directory() error = %v", err)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging directory still exists: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(destination, "index.md"))
	if err != nil || string(data) != "complete" {
		t.Fatalf("published directory content = %q, error = %v", data, err)
	}

	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Directory(destination, existing); !errors.Is(err, os.ErrExist) {
		t.Fatalf("Directory() overwrite error = %v, want os.ErrExist", err)
	}
	data, err = os.ReadFile(filepath.Join(existing, "keep.txt"))
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing directory changed: %q, error = %v", data, err)
	}
}

func TestConcurrentFilePublicationHasSingleWinner(t *testing.T) {
	const writers = 12
	root := t.TempDir()
	destination := filepath.Join(root, "shared.dat")
	var successes atomic.Int32
	var wait sync.WaitGroup
	for i := 0; i < writers; i++ {
		source := filepath.Join(root, filepath.Base(filepath.Join("source", string(rune('a'+i)))))
		if err := os.WriteFile(source, []byte{byte(i)}, 0o600); err != nil {
			t.Fatal(err)
		}
		wait.Add(1)
		go func(source string) {
			defer wait.Done()
			if err := File(source, destination); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, os.ErrExist) {
				t.Errorf("File() error = %v, want success or os.ErrExist", err)
			}
		}(source)
	}
	wait.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful publishers = %d, want exactly 1", got)
	}
}
