package main

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestNewRecordCommandStruct(t *testing.T) {
	cmd := newRecordCommandStruct()

	// Ruby-compatible defaults
	if cmd.RecorderOpt.Output != "perfmonger.pgr.gz" {
		t.Errorf("Output = %q, want %q", cmd.RecorderOpt.Output, "perfmonger.pgr.gz")
	}
	if !cmd.RecorderOpt.NoNet {
		t.Error("NoNet should be true by default")
	}
	if !cmd.RecorderOpt.Gzip {
		t.Error("Gzip should be true by default")
	}
	if cmd.Kill {
		t.Error("Kill should be false by default")
	}
	if cmd.Status {
		t.Error("Status should be false by default")
	}
	if cmd.NoGzip {
		t.Error("NoGzip should be false by default")
	}
	if cmd.RecordIntr {
		t.Error("RecordIntr should be false by default")
	}
	if cmd.Verbose {
		t.Error("Verbose should be false by default")
	}
}

func TestRecordCommand_ValidateOptions(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*recordCommand)
		wantErr string
	}{
		{
			name:    "valid defaults",
			setup:   func(cmd *recordCommand) {},
			wantErr: "",
		},
		{
			name: "kill and status mutually exclusive",
			setup: func(cmd *recordCommand) {
				cmd.Kill = true
				cmd.Status = true
			},
			wantErr: "--kill and --status cannot be used together",
		},
		{
			name: "negative interval",
			setup: func(cmd *recordCommand) {
				cmd.RecorderOpt.Interval = -1 * time.Second
			},
			wantErr: "interval must be positive",
		},
		{
			name: "negative timeout",
			setup: func(cmd *recordCommand) {
				cmd.RecorderOpt.Timeout = -5 * time.Second
			},
			wantErr: "timeout cannot be negative",
		},
		{
			name: "negative start delay",
			setup: func(cmd *recordCommand) {
				cmd.RecorderOpt.StartDelay = -2 * time.Second
			},
			wantErr: "start-delay cannot be negative",
		},
		{
			name: "kill alone skips validation",
			setup: func(cmd *recordCommand) {
				cmd.Kill = true
			},
			wantErr: "",
		},
		{
			name: "status alone skips validation",
			setup: func(cmd *recordCommand) {
				cmd.Status = true
			},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newRecordCommandStruct()
			tt.setup(cmd)
			err := cmd.validateOptions()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateOptions() unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Errorf("validateOptions() expected error %q, got nil", tt.wantErr)
				} else if err.Error() != tt.wantErr {
					t.Errorf("validateOptions() error = %q, want %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

func TestNewRecordCommand(t *testing.T) {
	cmd := newRecordCommand()

	if cmd.Use != "record [options]" {
		t.Errorf("Use = %q, want %q", cmd.Use, "record [options]")
	}

	// Verify expected flags exist
	expectedFlags := []string{
		"disk", "logfile", "interval", "start-delay", "timeout",
		"kill", "status", "background", "record-intr",
		"no-cpu", "no-net", "no-mem", "no-cpufreq", "no-gzip", "no-interval-backoff",
		"verbose",
	}
	for _, name := range expectedFlags {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected flag %q to be defined", name)
		}
	}

	// Verify short flags
	shortFlags := []string{"d", "l", "i", "s", "t", "v"}
	for _, s := range shortFlags {
		if cmd.Flags().ShorthandLookup(s) == nil {
			t.Errorf("expected short flag %q to be defined", s)
		}
	}
}

// deadPID starts a short-lived child process, waits for it to exit, and
// returns its PID, which is then reliably not alive.
func deadPID(t *testing.T) int {
	t.Helper()
	child := exec.Command("true")
	if err := child.Run(); err != nil {
		t.Fatalf("failed to run short-lived child: %v", err)
	}
	return child.ProcessState.Pid()
}

func TestRemoveStaleSessionFileRemovesDeadPID(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	dead := deadPID(t)
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", dead)), 0644); err != nil {
		t.Fatal(err)
	}

	removeStaleSessionFile(dead)

	if _, err := os.Stat(sf); !os.IsNotExist(err) {
		t.Errorf("session file holding dead PID should be removed, stat err = %v", err)
	}
}

func TestRemoveStaleSessionFileKeepsDifferentPID(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	dead := deadPID(t)
	// A fresh recorder wrote its own (live) PID after the dead one was read.
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0644); err != nil {
		t.Fatal(err)
	}

	removeStaleSessionFile(dead)

	if _, err := os.Stat(sf); err != nil {
		t.Errorf("session file holding a different PID must survive: %v", err)
	}
}

func TestRemoveStaleSessionFileMissingFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	// Must not panic or create the session file.
	removeStaleSessionFile(deadPID(t))
	sf, _ := sessionFilePath()
	if _, err := os.Stat(sf); !os.IsNotExist(err) {
		t.Errorf("session file should not exist, stat err = %v", err)
	}
}

func TestRemoveStaleSessionFileKeepsAliveProcess(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf, _ := sessionFilePath()
	pid := os.Getpid()
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", pid)), 0644); err != nil {
		t.Fatal(err)
	}

	// The process is still alive, so the file must not be removed.
	removeStaleSessionFile(pid)

	if _, err := os.Stat(sf); err != nil {
		t.Errorf("session file of a live process must survive: %v", err)
	}
}

func TestRemoveStaleSessionFileWaitsForLock(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	dead := deadPID(t)
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", dead)), 0644); err != nil {
		t.Fatal(err)
	}

	// Hold the lock that recorder.WriteSessionFile takes.
	fd, err := syscall.Open(lockFilePath(), syscall.O_RDONLY|syscall.O_CREAT, 0644)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		removeStaleSessionFile(dead)
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("removeStaleSessionFile completed while the lock was held")
	case <-time.After(200 * time.Millisecond):
	}

	// A new recorder replaces the stale PID while holding the lock.
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(fd, syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("removeStaleSessionFile did not complete after the lock was released")
	}
	if _, err := os.Stat(sf); err != nil {
		t.Errorf("session file written under the lock must survive: %v", err)
	}
}

func TestGetRunningSessionPIDRemovesDeadSession(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	dead := deadPID(t)
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", dead)), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := newRecordCommandStruct()
	if pid := cmd.getRunningSessionPID(); pid != 0 {
		t.Errorf("getRunningSessionPID() = %d, want 0 for a dead PID", pid)
	}
	if _, err := os.Stat(sf); !os.IsNotExist(err) {
		t.Errorf("stale session file should be removed, stat err = %v", err)
	}
}

func TestRemoveStaleSessionFileKeepsUnparsableContent(t *testing.T) {
	for name, content := range map[string]string{
		"garbage": "not-a-pid\n",
		"empty":   "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			sf, err := sessionFilePath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sf, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}

			removeStaleSessionFile(deadPID(t))

			if _, err := os.Stat(sf); err != nil {
				t.Errorf("session file with %s content must survive: %v", name, err)
			}
		})
	}
}

// holdSessionLock takes the exclusive lock that recorder.WriteSessionFile
// takes and returns a function that releases it.
func holdSessionLock(t *testing.T) func() {
	t.Helper()
	fd, err := syscall.Open(lockFilePath(), syscall.O_RDONLY|syscall.O_CREAT, 0644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		syscall.Close(fd)
		t.Fatal(err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		syscall.Flock(fd, syscall.LOCK_UN)
		syscall.Close(fd)
	}
	t.Cleanup(release)
	return release
}

// writeSessionPID writes pid to the session file in the current TMPDIR.
func writeSessionPID(t *testing.T, pid int) string {
	t.Helper()
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sf, []byte(fmt.Sprintf("%d\n", pid)), 0644); err != nil {
		t.Fatal(err)
	}
	return sf
}

// TestGetRunningSessionPIDWaitsForLockBeforeRemoving guards the call site in
// getRunningSessionPID: a stale session file must only be removed under the
// lock, so a file rewritten by a new recorder while the lock is held survives.
func TestGetRunningSessionPIDWaitsForLockBeforeRemoving(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sf := writeSessionPID(t, deadPID(t))
	release := holdSessionLock(t)

	result := make(chan int, 1)
	go func() {
		result <- newRecordCommandStruct().getRunningSessionPID()
	}()

	select {
	case pid := <-result:
		t.Fatalf("getRunningSessionPID returned %d while the lock was held", pid)
	case <-time.After(300 * time.Millisecond):
	}

	// A new recorder replaces the stale PID while holding the lock.
	writeSessionPID(t, os.Getpid())
	release()

	select {
	case pid := <-result:
		if pid != 0 {
			t.Errorf("getRunningSessionPID() = %d, want 0 for the dead PID it read", pid)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("getRunningSessionPID did not complete after the lock was released")
	}
	if _, err := os.Stat(sf); err != nil {
		t.Errorf("session file written under the lock must survive: %v", err)
	}
}

// TestKillSessionWaitsForLockBeforeRemoving guards the call site in
// killSession: after stopping the recorder, the session file must only be
// removed under the lock, so a file written by a recorder that started in
// between survives.
func TestKillSessionWaitsForLockBeforeRemoving(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())

	// A stand-in for the running recorder. Reap it as soon as it exits so
	// that killSession's liveness check does not see a zombie.
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatalf("failed to start child: %v", err)
	}
	reaped := make(chan struct{})
	go func() {
		child.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		child.Process.Kill()
		<-reaped
	})

	sf := writeSessionPID(t, child.Process.Pid)
	release := holdSessionLock(t)

	result := make(chan error, 1)
	go func() {
		result <- newRecordCommandStruct().killSession()
	}()

	// killSession stops the child, then must block on the lock before
	// touching the session file.
	select {
	case <-reaped:
	case <-time.After(5 * time.Second):
		t.Fatal("killSession did not stop the child process")
	}
	select {
	case err := <-result:
		t.Fatalf("killSession returned (err=%v) while the lock was held", err)
	case <-time.After(1 * time.Second):
	}

	// A new recorder writes its own PID while holding the lock.
	writeSessionPID(t, os.Getpid())
	release()

	select {
	case err := <-result:
		if err != nil {
			t.Errorf("killSession() error = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("killSession did not complete after the lock was released")
	}
	if _, err := os.Stat(sf); err != nil {
		t.Errorf("session file written under the lock must survive: %v", err)
	}
}

type signalCall struct {
	pid int
	sig syscall.Signal
}

// fakeSignalProcess replaces signalProcess with a recorder that never calls
// the real syscall and always fails, so that a test feeding non-positive PIDs
// cannot signal real processes even if the guards under test are removed.
func fakeSignalProcess(t *testing.T) *[]signalCall {
	t.Helper()
	calls := &[]signalCall{}
	orig := signalProcess
	signalProcess = func(pid int, sig syscall.Signal) error {
		*calls = append(*calls, signalCall{pid, sig})
		return syscall.ESRCH
	}
	t.Cleanup(func() { signalProcess = orig })
	return calls
}

// assertNoInvalidSignal fails if any recorded call targets a PID that is not
// positive or that the kernel's 32-bit pid_t would truncate.
func assertNoInvalidSignal(t *testing.T, calls *[]signalCall) {
	t.Helper()
	for _, c := range *calls {
		if c.pid <= 0 || c.pid > math.MaxInt32 {
			t.Errorf("signalProcess called with invalid pid %d (sig %v)", c.pid, c.sig)
		}
	}
}

// invalidSessionPIDs are session file values that must never be signalled:
// non-positive values, and values above math.MaxInt32, which kill(2) would
// truncate to a 32-bit pid_t (4294967295 -> -1, 4294967296 -> 0,
// 8589922247 -> -12345, 9223372036854775807 -> -1).
var invalidSessionPIDs = []int64{
	-1, 0, -12345, -2147483648,
	2147483648, 4294967295, 4294967296, 8589922247, 9223372036854775807,
}

// writeSessionContent writes raw content to the session file in the current
// TMPDIR.
func writeSessionContent(t *testing.T, content string) string {
	t.Helper()
	sf, err := sessionFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sf, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return sf
}

// invalidPIDAsInt converts v to int, skipping the test where int is 32 bits.
func invalidPIDAsInt(t *testing.T, v int64) int {
	t.Helper()
	if int64(int(v)) != v {
		t.Skipf("%d does not fit in int on this platform", v)
	}
	return int(v)
}

func TestGetRunningSessionPIDRejectsInvalidPID(t *testing.T) {
	for _, v := range invalidSessionPIDs {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			calls := fakeSignalProcess(t)
			sf := writeSessionContent(t, fmt.Sprintf("%d\n", v))

			if got := newRecordCommandStruct().getRunningSessionPID(); got != 0 {
				t.Errorf("getRunningSessionPID() = %d, want 0", got)
			}
			assertNoInvalidSignal(t, calls)
			if _, err := os.Stat(sf); err != nil {
				t.Errorf("session file must be left in place: %v", err)
			}
		})
	}
}

func TestKillSessionRejectsInvalidPID(t *testing.T) {
	for _, v := range invalidSessionPIDs {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			calls := fakeSignalProcess(t)
			sf := writeSessionContent(t, fmt.Sprintf("%d\n", v))

			err := newRecordCommandStruct().killSession()
			if err == nil || err.Error() != "no session running" {
				t.Errorf("killSession() error = %v, want \"no session running\"", err)
			}
			if len(*calls) != 0 {
				t.Errorf("no signal expected, got %v", *calls)
			}
			if _, err := os.Stat(sf); err != nil {
				t.Errorf("session file must be left in place: %v", err)
			}
		})
	}
}

func TestRemoveStaleSessionFileIgnoresInvalidPID(t *testing.T) {
	for _, v := range invalidSessionPIDs {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			pid := invalidPIDAsInt(t, v)
			t.Setenv("TMPDIR", t.TempDir())
			calls := fakeSignalProcess(t)
			sf := writeSessionContent(t, fmt.Sprintf("%d\n", v))

			removeStaleSessionFile(pid)

			assertNoInvalidSignal(t, calls)
			if _, err := os.Stat(sf); err != nil {
				t.Errorf("session file must be left in place: %v", err)
			}
		})
	}
}
