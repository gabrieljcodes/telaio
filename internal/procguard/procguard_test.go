package procguard

import (
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestManagedCmdStopKillsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}

	// Trap SIGTERM inside the child so Stop() must escalate to SIGKILL on the process group,
	// and spawn a background grandchild to verify the entire group is cleaned up.
	cmd := exec.Command("sh", "-c", "trap '' TERM; (sleep 30) & sleep 30")
	mc := Wrap(cmd)
	if err := mc.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	pid := mc.PID()
	if pid <= 0 {
		t.Fatalf("expected positive PID, got %d", pid)
	}
	// Let the shell install the trap and spawn the grandchild.
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	if err := mc.Stop(150 * time.Millisecond); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Stop took too long: %v", elapsed)
	}

	// Calling Stop a second time must be a safe no-op.
	if err := mc.Stop(50 * time.Millisecond); err != nil {
		t.Fatalf("second Stop failed: %v", err)
	}

	// Give the OS a brief moment to reap the process group, then verify no process remains in -pid.
	time.Sleep(50 * time.Millisecond)
	if err := syscall.Kill(-pid, 0); err == nil {
		t.Fatalf("expected process group %d to be dead, but signal 0 succeeded", pid)
	}
}
