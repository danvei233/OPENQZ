package updater

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"openqz/update/updatesource"
)

// Run a real parent and worker from the file that will be renamed. In
// particular this catches Windows locks that a byte-buffer test cannot.
func TestSupervisedReplacement(t *testing.T) {
	if os.Getenv("OQZ_TEST_TRIAL") != "" {
		trialProcess(t)
		return
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.ReadFile(exe)
	if e != nil {
		t.Fatal(e)
	}
	for _, phase := range []string{"reverted", "success"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "openqz.exe")
			if err := os.WriteFile(target, old, 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, target, "-test.run=^TestSupervisedReplacement$")
			cmd.Env = append(os.Environ(), "OQZ_TEST_TRIAL="+phase)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			j, e := readJournal(workdir(target, updatesource.Master))
			if e != nil || len(j.History) != 1 || j.History[0].Phase != phase {
				t.Fatalf("outcome: %v %+v", e, j)
			}
			got, _ := digestPath(target)
			if phase == "reverted" && got != fileDigest(old) {
				t.Fatal("backup was not restored")
			}
			if phase == "success" {
				if j.Backup == nil || j.Backup.Hash != fileDigest(old) || got == fileDigest(old) {
					t.Fatal("missing backup or new program")
				}
				if _, e := j.Backup.read(workdir(target, updatesource.Master)); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func trialProcess(t *testing.T) {
	path, _ := os.Executable()
	dir := workdir(path, updatesource.Master)
	if os.Getenv(workerEnv) == "" {
		if e := supervise(context.Background(), path, dir); e != nil {
			t.Fatal(e)
		}
		return
	}
	j, e := readJournal(dir)
	if e != nil {
		t.Fatal(e)
	}
	if j.Active != nil {
		m := &Manager{dir: dir, current: "v2.0.0"}
		m.Ready()
		for i := 0; i < 150; i++ {
			if !m.AwaitingHealth() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("health acknowledgement timed out")
	}
	if len(j.History) > 0 {
		return
	}
	old, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	j.Original = &fileRef{id(), "v1.0.0", fileDigest(old)}
	candidate := append(old, []byte("v2")...)
	if os.Getenv("OQZ_TEST_TRIAL") == "reverted" {
		candidate = []byte("not an executable")
	}
	j.Active = &Task{Phase: "restarting", Version: "v2.0.0", Action: "install"}
	j.Candidate = &fileRef{id(), "v2.0.0", fileDigest(candidate)}
	if e = writeFile(filepath.Join(dir, j.Candidate.ID), candidate); e != nil {
		t.Fatal(e)
	}
	if e = j.save(dir); e != nil {
		t.Fatal(e)
	}
	os.Exit(RestartCode)
}
