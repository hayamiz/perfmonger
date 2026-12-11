package main

import (
	"fmt"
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
