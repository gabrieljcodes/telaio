//go:build linux

package procguard

import (
	"errors"
	"syscall"
)

type platformState struct{}

func (m *ManagedCmd) prepare() {
	if m.Cmd.SysProcAttr == nil {
		m.Cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	m.Cmd.SysProcAttr.Setpgid = true
	m.Cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

func (m *ManagedCmd) afterStart() error { return nil }

func (m *ManagedCmd) terminateGraceful() error {
	pid := m.PID()
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, syscall.SIGTERM)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (m *ManagedCmd) killGroup() error {
	pid := m.PID()
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (m *ManagedCmd) cleanup() {}
