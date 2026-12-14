package procguard

import (
	"errors"
	"os/exec"
	"sync"
	"time"
)

// ManagedCmd wraps an exec.Cmd with OS-level anti-orphan protection and reliable
// process-tree termination (SIGTERM -> SIGKILL on Unix; Job Object on Windows).
type ManagedCmd struct {
	Cmd *exec.Cmd

	mu      sync.Mutex
	started bool
	done    chan struct{}
	waitErr error
	platformState
}

// Wrap returns a ManagedCmd around cmd. Call Start() instead of cmd.Start().
func Wrap(cmd *exec.Cmd) *ManagedCmd {
	return &ManagedCmd{Cmd: cmd}
}

// Start configures anti-orphan OS attributes, starts the process, and begins tracking exit.
func (m *ManagedCmd) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return errors.New("procguard: process already started")
	}
	m.prepare()
	if err := m.Cmd.Start(); err != nil {
		return err
	}
	m.started = true
	m.done = make(chan struct{})

	if err := m.afterStart(); err != nil {
		// Fail closed: kill the process if OS confinement failed.
		_ = m.killGroup()
		_ = m.Cmd.Wait()
		close(m.done)
		m.cleanup()
		return err
	}

	go func() {
		err := m.Cmd.Wait()
		m.mu.Lock()
		m.waitErr = err
		m.cleanup()
		m.mu.Unlock()
		close(m.done)
	}()
	return nil
}

// PID returns the child process ID, or 0 if not started.
func (m *ManagedCmd) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Cmd == nil || m.Cmd.Process == nil {
		return 0
	}
	return m.Cmd.Process.Pid
}

// Done returns a channel closed once the process has exited and been reaped.
func (m *ManagedCmd) Done() <-chan struct{} {
	m.mu.Lock()
	ch := m.done
	m.mu.Unlock()
	return ch
}

// Wait blocks until the managed process exits and returns its exit error.
func (m *ManagedCmd) Wait() error {
	ch := m.Done()
	if ch == nil {
		return errors.New("procguard: process not started")
	}
	<-ch
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.waitErr
}

// Stop terminates the child process (and its descendants) gracefully, escalating to
// a hard kill if the process does not exit within grace.
func (m *ManagedCmd) Stop(grace time.Duration) error {
	ch := m.Done()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	default:
	}

	if grace <= 0 {
		grace = 2 * time.Second
	}

	_ = m.terminateGraceful()

	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-ch:
		return nil
	case <-timer.C:
		err := m.killGroup()
		<-ch
		return err
	}
}
