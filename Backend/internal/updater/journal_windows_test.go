package updater

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJournalPollingDoesNotAbortCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := writeFile(path, []byte("old")); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	time.AfterFunc(80*time.Millisecond, func() { reader.Close() })
	if err := writeFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "new" {
		t.Fatal("new state was not committed")
	}
}
