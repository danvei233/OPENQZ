package rotatelog

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func checkBudget(t *testing.T, dir string, perFile, total int64) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var used int64
	for _, file := range files {
		if file.Name() == "keep.txt" {
			continue
		}
		st, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > perFile {
			t.Fatalf("oversized %s: %d", file.Name(), st.Size())
		}
		used += st.Size()
	}
	if used > total {
		t.Fatalf("used %d of %d", used, total)
	}
}

func TestConcurrentStreamsAndRestart(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"old.jsonl.1", "events.jsonl", "keep.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 400), 0600); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := open(dir, "*.jsonl", 128, 300)
	if err != nil {
		t.Fatal(err)
	}
	checkBudget(t, dir, 128, 300)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Go(func() {
			for j := 0; j < 12; j++ {
				for _, file := range []string{fmt.Sprintf("plugin-%d.jsonl", i), "events.jsonl"} {
					if _, err := logs.Writer(file).Write(bytes.Repeat([]byte("x"), 51)); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	checkBudget(t, dir, 128, 300)
	logs, err = open(dir, "*.jsonl", 128, 128)
	if err != nil {
		t.Fatal(err)
	}
	checkBudget(t, dir, 128, 128)
	if _, err := logs.Writer("events.jsonl").Write([]byte("last")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil || !bytes.HasSuffix(data, []byte("last")) {
		t.Fatalf("latest event: %v %q", err, data)
	}
	if _, err := logs.Writer("../escape.jsonl").Write([]byte("x")); err == nil {
		t.Fatal("accepted path outside log directory")
	}
	if st, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil || st.Size() != 400 {
		t.Fatal("unrelated file removed")
	}
	checkBudget(t, dir, 128, 128)
}

func TestConfiguredBudget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENQZ_LOG_FILE_MB", "2")
	t.Setenv("OPENQZ_LOG_TOTAL_MB", "1")
	d, err := Open(dir, "openqz.log")
	if err != nil {
		t.Fatal(err)
	}
	writer := d.Writer("openqz.log")
	if _, err := writer.Write(make([]byte, (1<<20)+1)); err == nil {
		t.Fatal("accepted record over total limit")
	}
	for i := 0; i < 4; i++ {
		if _, err := writer.Write(make([]byte, 1<<19)); err != nil {
			t.Fatal(err)
		}
		checkBudget(t, dir, 1<<20, 1<<20)
	}
	t.Setenv("OPENQZ_LOG_TOTAL_MB", "0")
	if _, err := Open(dir, "openqz.log"); err == nil {
		t.Fatal("accepted invalid limit")
	}
}
