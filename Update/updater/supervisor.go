package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"openqz/update/updatesource"
)

const workerEnv = "OPENQZ_SUPERVISED_WORKER"
const RestartCode = 42

var workerPID atomic.Uint32

// WorkerPID lets the Windows service authenticate its child on the admin pipe.
func WorkerPID() uint32 { return workerPID.Load() }
func IsWorker() bool    { return os.Getenv(workerEnv) != "" }

// The original process stays registered with systemd/SCM/NSSM; the HTTP
// worker can be replaced without asking a shell or a service manager for privileges.
func Supervise(version string) (bool, error) {
	return superviseRelease(version, updatesource.Master, runService)
}

// The controller already owns SCM registration and receives stop via ctx.
func SuperviseController(ctx context.Context, version string) (bool, error) {
	return superviseRelease(version, updatesource.Controller, func(run func(context.Context) error) error { return run(ctx) })
}

func superviseRelease(version string, product updatesource.Product, serviceLoop func(func(context.Context) error) error) (bool, error) {
	if IsWorker() || !isRelease(version) || containerized() {
		return false, nil
	}
	path, e := os.Executable()
	if e != nil {
		return true, e
	}
	return true, serviceLoop(func(ctx context.Context) error { return supervise(ctx, path, workdir(path, product)) })
}

func supervise(ctx context.Context, exe, dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Print("更新目录不可写，已关闭在线安装")
		return runChild(ctx, exe, dir, "readonly", nil)
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 && enforcePermissions {
		return errors.New("更新目录不安全")
	}
	lock := flock.New(filepath.Join(dir, "lock"))
	ok, e := lock.TryLock()
	if e != nil {
		return runChild(ctx, exe, dir, "readonly", nil)
	}
	if !ok {
		return errors.New("已有进程使用此更新目录")
	}
	defer lock.Unlock()
	j, e := readJournal(dir)
	if e != nil {
		return e
	}
	// Recover a supervisor restart in the middle of a transaction. Never
	// execute a staged job unless the previous child explicitly requested it.
	if j.Active != nil {
		if j.Active.Phase == "health" && j.Original != nil && j.Candidate != nil {
			digest, e := digestPath(exe)
			if e != nil {
				return e
			}
			if digest == j.Candidate.Hash {
				if e = restoreBinary(exe, filepath.Join(dir, j.Original.ID), j.Original.Hash); e != nil {
					return e
				}
			} else if digest != j.Original.Hash {
				return errors.New("无法识别中断更新时的程序版本")
			}
		}
		if e = complete(dir, &j, "failed", "上次更新意外中断，已保留原版本"); e != nil {
			return e
		}
	}
	var trial *journal
	for ctx.Err() == nil {
		e = runChild(ctx, exe, dir, id(), trial)
		if trial != nil && trial.Active != nil {
			// The candidate failed to start, exited early, or timed out.
			if err := restoreBinary(exe, filepath.Join(dir, j.Original.ID), j.Original.Hash); err != nil {
				return fmt.Errorf("恢复备份失败：%w", err)
			}
			reason := "新版本启动检查未通过，已恢复原程序"
			if e != nil {
				reason += "：" + e.Error()
			}
			if err := complete(dir, &j, "reverted", reason); err != nil {
				return err
			}
			trial = nil
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != RestartCode {
			return e
		}
		j, e = readJournal(dir)
		if e != nil {
			return e
		}
		if j.Active == nil || j.Active.Phase != "restarting" || j.Candidate == nil || j.Original == nil {
			return errors.New("无效的更新重启请求")
		}
		if e = apply(exe, dir, &j); e != nil {
			if err := complete(dir, &j, "failed", "替换失败："+e.Error()); err != nil {
				return err
			}
			trial = nil
			continue
		}
		trial = &j
	}
	return nil
}

func apply(exe, dir string, j *journal) error {
	b, e := j.Candidate.read(dir)
	if e != nil {
		return e
	}
	hash, e := digestPath(exe)
	if e != nil || hash != j.Original.Hash {
		return errors.New("原程序在更新期间发生变化")
	}
	j.Active.Phase = "health"
	j.Active.Progress = 95
	if e = j.save(dir); e != nil {
		return e
	}
	return replaceBinary(exe, filepath.Join(dir, j.Original.ID), b)
}

func complete(dir string, j *journal, phase, reason string) error {
	candidate, obsolete := j.Candidate, j.Original
	next := *j
	if phase == "success" {
		obsolete, next.Backup = j.Backup, j.Original
	}
	next.finish(phase, reason)
	if err := next.save(dir); err != nil {
		return err
	}
	*j = next
	if candidate != nil {
		candidate.remove(dir)
	}
	if obsolete != nil {
		obsolete.remove(dir)
	}
	return nil
}

func runChild(ctx context.Context, exe, dir, nonce string, j *journal) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), workerEnv+"="+nonce)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	pipe, e := cmd.StdinPipe()
	if e != nil {
		return e
	}
	defer pipe.Close()
	if e = cmd.Start(); e != nil {
		return e
	}
	workerPID.Store(uint32(cmd.Process.Pid))
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		workerPID.Store(0)
		done <- err
	}()
	stop := func() {
		pipe.Close()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			cmd.Process.Kill()
			<-done
		}
	}
	if j != nil {
		ready := filepath.Join(dir, "ready")
		defer os.Remove(ready)
		deadline := time.NewTimer(90 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		var since time.Time
		for j.Active != nil {
			select {
			case e := <-done:
				return e
			case <-ctx.Done():
				stop()
				return nil
			case <-deadline.C:
				stop()
				return errors.New("90 秒内未通过服务健康检查")
			case <-tick.C:
				b, _ := os.ReadFile(ready)
				if string(b) != nonce+" "+j.Candidate.Version {
					continue
				}
				if since.IsZero() {
					since = time.Now()
				}
				if time.Since(since) >= 5*time.Second {
					if e = complete(dir, j, "success", ""); e != nil {
						stop()
						return e
					}
					os.Remove(ready)
				}
			}
		}
	}
	select {
	case e := <-done:
		return e
	case <-ctx.Done():
		stop()
		return nil
	}
}

// A closed pipe means the service manager asked us to stop, or the
// supervisor died. Do not leave an orphan HTTP process behind.
func ParentStopped() <-chan struct{} {
	if os.Getenv(workerEnv) == "" {
		return nil
	}
	ch := make(chan struct{})
	go func() { io.Copy(io.Discard, os.Stdin); close(ch) }()
	return ch
}

func (m *Manager) AwaitingHealth() bool {
	j, e := readJournal(m.dir)
	return e == nil && j.Active != nil && j.Active.Phase == "health"
}

// Called after DB/bootstrap, static assets and an actual HTTP health probe.
func (m *Manager) Ready() {
	nonce := os.Getenv(workerEnv)
	if nonce == "" || nonce == "readonly" {
		return
	}
	j, e := readJournal(m.dir)
	if e == nil && j.Active != nil && j.Active.Phase == "health" {
		if e = writeFile(filepath.Join(m.dir, "ready"), []byte(nonce+" "+m.current)); e != nil {
			log.Print("无法提交更新健康检查：", e)
		}
	}
}
