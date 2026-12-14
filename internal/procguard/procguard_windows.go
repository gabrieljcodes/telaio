//go:build windows

package procguard

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000
	processSetQuota                        = 0x0100
	processTerminate                       = 0x0001
)

var (
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW        = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObj   = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject      = kernel32.NewProc("TerminateJobObject")
	procOpenProcess             = kernel32.NewProc("OpenProcess")
	procCloseHandle             = kernel32.NewProc("CloseHandle")
)

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	_                       uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	_                       uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type platformState struct {
	jobHandle syscall.Handle
}

func (m *ManagedCmd) prepare() {}

func (m *ManagedCmd) afterStart() error {
	if m.Cmd == nil || m.Cmd.Process == nil {
		return nil
	}
	hJob, _, err := procCreateJobObjectW.Call(0, 0)
	if hJob == 0 {
		return fmt.Errorf("CreateJobObjectW: %w", err)
	}
	job := syscall.Handle(hJob)

	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r1, _, err := procSetInformationJobObject.Call(
		uintptr(job),
		uintptr(jobObjectExtendedLimitInformationClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r1 == 0 {
		_, _, _ = procCloseHandle.Call(uintptr(job))
		return fmt.Errorf("SetInformationJobObject: %w", err)
	}

	hProc, _, err := procOpenProcess.Call(
		uintptr(processSetQuota|processTerminate),
		0,
		uintptr(uint32(m.Cmd.Process.Pid)),
	)
	if hProc == 0 {
		_, _, _ = procCloseHandle.Call(uintptr(job))
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer func() { _, _, _ = procCloseHandle.Call(hProc) }()

	r2, _, err := procAssignProcessToJobObj.Call(uintptr(job), hProc)
	if r2 == 0 {
		_, _, _ = procCloseHandle.Call(uintptr(job))
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}

	m.jobHandle = job
	return nil
}

func (m *ManagedCmd) terminateGraceful() error {
	return m.killGroup()
}

func (m *ManagedCmd) killGroup() error {
	m.mu.Lock()
	job := m.jobHandle
	m.mu.Unlock()
	if job != 0 {
		r1, _, err := procTerminateJobObject.Call(uintptr(job), 1)
		if r1 != 0 {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if m.Cmd != nil && m.Cmd.Process != nil {
		return m.Cmd.Process.Kill()
	}
	return nil
}

func (m *ManagedCmd) cleanup() {
	if m.jobHandle != 0 {
		_, _, _ = procCloseHandle.Call(uintptr(m.jobHandle))
		m.jobHandle = 0
	}
}
