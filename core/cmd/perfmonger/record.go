package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/hayamiz/perfmonger/core/cmd/perfmonger-core/recorder"
)

// Environment variable used as a sentinel for the re-exec daemonization pattern.
// When set, the process knows it is the background child and should not fork again.
const daemonEnvKey = "PERFMONGER_DAEMON_CHILD"

// secondsDurationValue is a custom flag value that accepts float64 seconds (Ruby-compatible)
type secondsDurationValue struct {
	target *time.Duration
}

func (s *secondsDurationValue) String() string {
	if s.target == nil {
		return "0s"
	}
	return s.target.String()
}

func (s *secondsDurationValue) Set(value string) error {
	// Try parsing as float64 seconds first (Ruby compatibility)
	if seconds, err := strconv.ParseFloat(value, 64); err == nil {
		*s.target = time.Duration(seconds * float64(time.Second))
		return nil
	}
	
	// Fall back to duration parsing
	duration, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("invalid duration format: %v", err)
	}
	*s.target = duration
	return nil
}

func (s *secondsDurationValue) Type() string {
	return "duration"
}

// recordCommand represents the record command with direct RecorderOption setting
type recordCommand struct {
	// Direct field (no embedding) for maximum efficiency
	RecorderOpt *recorder.RecorderOption
	
	// Ruby-specific options only
	Kill       bool
	Status     bool
	RecordIntr bool
	NoGzip     bool
	Verbose    bool
}

// newRecordCommandStruct creates recordCommand with Ruby-compatible defaults
func newRecordCommandStruct() *recordCommand {
	opt := recorder.NewRecorderOption()
	// Ruby defaults differ from recorder defaults
	opt.Output = "perfmonger.pgr.gz"  // default logfile name
	opt.NoNet = true                  // default: don't record network
	opt.Gzip = true                   // default: use gzip
	
	return &recordCommand{
		RecorderOpt: opt,
		Kill:        false,
		Status:      false,
		RecordIntr:  false,
		NoGzip:      false,
		Verbose:     false,
	}
}

// validateOptions performs validation using cobra's PreRunE approach
func (cmd *recordCommand) validateOptions() error {
	// Validate mutually exclusive options
	if cmd.Kill && cmd.Status {
		return fmt.Errorf("--kill and --status cannot be used together")
	}
	
	// If kill or status, no other validation needed
	if cmd.Kill || cmd.Status {
		return nil
	}
	
	// Validate timing parameters (order matters for test expectations)
	if cmd.RecorderOpt.Timeout < 0 {
		return fmt.Errorf("timeout cannot be negative")
	}
	
	if cmd.RecorderOpt.StartDelay < 0 {
		return fmt.Errorf("start-delay cannot be negative")
	}
	
	// Validate interval last (since it's always set)
	if cmd.RecorderOpt.Interval <= 0 {
		return fmt.Errorf("interval must be positive")
	}
	
	return nil
}

// run executes the record command logic with direct API calls
func (cmd *recordCommand) run() error {
	// Handle kill command
	if cmd.Kill {
		return cmd.killSession()
	}
	
	// Handle status command
	if cmd.Status {
		return cmd.showStatus()
	}
	
	// Handle background check
	if cmd.RecorderOpt.Background {
		if sessionPID := cmd.getRunningSessionPID(); sessionPID > 0 {
			return fmt.Errorf("another perfmonger is already running in background mode")
		}
	}
	
	// Execute normal recording with minimal processing
	return cmd.executeRecord()
}

// sessionFilePath returns the path to the session PID file
func sessionFilePath() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("failed to get current user: %v", err)
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("perfmonger-%s-session.pid", u.Username)), nil
}

// lockFilePath returns the path to the lock file
func lockFilePath() string {
	return filepath.Join(os.TempDir(), ".perfmonger.lock")
}

// signalProcess sends a signal to a process. It is a package variable so that
// tests can verify, without signalling anything real, which PIDs are targeted.
var signalProcess = syscall.Kill

// validSessionPID reports whether pid can name a single process. kill(2)
// addresses a process group or every process for 0 and negative values, and
// it takes a 32-bit pid_t, so the kernel would truncate a larger value (for
// example 4294967295 becomes -1). Such a PID must never be signalled.
func validSessionPID(pid int) bool {
	return pid > 0 && pid <= math.MaxInt32
}

// parseSessionPID parses the content of a session file. It returns false for
// unparsable content and for any PID that validSessionPID rejects.
func parseSessionPID(data []byte) (int, bool) {
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || !validSessionPID(pid) {
		return 0, false
	}
	return pid, true
}

// killSession kills a running background session (Ruby-compatible)
func (cmd *recordCommand) killSession() error {
	pid := cmd.getRunningSessionPID()
	if !validSessionPID(pid) {
		fmt.Fprintln(os.Stderr, "[ERROR] No perfmonger record session is running.")
		return fmt.Errorf("no session running")
	}

	// Send SIGINT and wait with exponential backoff (Ruby-compatible)
	sleepTime := 50 * time.Millisecond
	for try := 0; try < 5; try++ {
		if err := signalProcess(pid, syscall.SIGINT); err != nil {
			// Process already gone — success
			break
		}
		time.Sleep(sleepTime)
		sleepTime *= 2
	}

	// Final check: is the process still alive?
	if err := signalProcess(pid, 0); err == nil {
		fmt.Fprintf(os.Stderr, "[ERROR] Cannot stop perfmonger record session correctly. PID=%d\n", pid)
		return fmt.Errorf("failed to stop session PID=%d", pid)
	}

	// Clean up session file (re-validated under the lock)
	removeStaleSessionFile(pid)

	return nil
}

// removeStaleSessionFile removes the session file only if, while holding the
// same exclusive lock that recorder.WriteSessionFile takes, it still contains
// deadPID and that process is still gone. This prevents deleting a session
// file written by a recorder that started after deadPID was observed dead.
// If the lock cannot be taken, nothing is removed; a later call cleans up.
func removeStaleSessionFile(deadPID int) {
	// An invalid PID never names a single dead process, so never act on one.
	if !validSessionPID(deadPID) {
		return
	}

	sf, err := sessionFilePath()
	if err != nil {
		return
	}

	fd, err := syscall.Open(lockFilePath(), syscall.O_RDONLY|syscall.O_CREAT, 0644)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		return
	}
	defer syscall.Flock(fd, syscall.LOCK_UN)

	data, err := os.ReadFile(sf)
	if err != nil {
		return
	}
	currentPID, ok := parseSessionPID(data)
	if !ok || currentPID != deadPID {
		return
	}
	if signalProcess(deadPID, 0) == nil {
		return
	}
	os.Remove(sf)
}

// showStatus shows status of running session (Ruby-compatible)
func (cmd *recordCommand) showStatus() error {
	pid := cmd.getRunningSessionPID()
	if pid == 0 {
		fmt.Fprintln(os.Stderr, "[ERROR] No perfmonger record session is running.")
		return fmt.Errorf("no session running")
	}

	// Read /proc/<PID>/cmdline
	cmdlineBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		fmt.Fprintln(os.Stderr, "[ERROR] No perfmonger-recorder is running.")
		return fmt.Errorf("cannot read process info")
	}

	parts := strings.Split(string(cmdlineBytes), "\x00")
	exe := ""
	args := ""
	if len(parts) > 0 {
		exe = parts[0]
	}
	if len(parts) > 1 {
		args = strings.Join(parts[1:], " ")
	}

	// Get start time from /proc/<PID> mtime
	procInfo, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	if err != nil {
		fmt.Fprintln(os.Stderr, "[ERROR] No perfmonger-recorder is running.")
		return fmt.Errorf("cannot stat process")
	}
	startTime := procInfo.ModTime()
	elapsed := int(time.Since(startTime).Seconds())

	fmt.Printf("==== perfmonger record is running (PID: %d) ====\n\n", pid)
	fmt.Printf("* Running executable: %s\n", exe)
	fmt.Printf("* Arguments: %s\n", args)
	fmt.Printf("* Started at %s (running %d sec)\n\n", startTime.Format(time.RFC3339), elapsed)

	return nil
}

// getRunningSessionPID returns PID of running session, 0 if none
func (cmd *recordCommand) getRunningSessionPID() int {
	sf, err := sessionFilePath()
	if err != nil {
		return 0
	}

	data, err := os.ReadFile(sf)
	if err != nil {
		return 0
	}

	// An unparsable or invalid PID (see validSessionPID) makes the file
	// invalid: it is reported as no session, never signalled and left alone.
	pid, ok := parseSessionPID(data)
	if !ok {
		return 0
	}

	// Check if the process is actually alive
	if err := signalProcess(pid, 0); err != nil {
		// Process is dead — clean up stale session file
		removeStaleSessionFile(pid)
		return 0
	}

	return pid
}

// executeRecord runs the actual recording using direct API with minimal processing
func (cmd *recordCommand) executeRecord() error {
	// Apply Ruby-specific logic (minimal processing only)
	cmd.applyRubySpecificLogic()

	if os.Getenv("PERFMONGER_DEBUG") != "" {
		cmd.RecorderOpt.Debug = true
	}

	// --ready-fd/--stop-fd depend on inherited file descriptors, which the
	// background re-exec detaches. Reject the combination before daemonizing so
	// the failure is reported here (exit 1) rather than lost in the detached
	// child.
	if cmd.RecorderOpt.Background &&
		(cmd.RecorderOpt.ReadyFd >= 0 || cmd.RecorderOpt.StopFd >= 0) {
		fmt.Fprintf(os.Stderr, "[ERROR] --ready-fd/--stop-fd cannot be used with --background\n")
		os.Exit(1)
	}

	// Resolve output path to absolute BEFORE daemonize (which changes cwd to /)
	if cmd.RecorderOpt.Output != "-" && !filepath.IsAbs(cmd.RecorderOpt.Output) {
		absPath, err := filepath.Abs(cmd.RecorderOpt.Output)
		if err != nil {
			return fmt.Errorf("failed to resolve output path: %v", err)
		}
		cmd.RecorderOpt.Output = absPath
	}

	// Handle background mode: re-exec as a detached child process.
	// Go's runtime is not fork-safe (goroutines, GC), so we use the
	// re-exec pattern: the parent launches a copy of itself with a
	// sentinel env var, then exits. The child detects the sentinel,
	// skips daemonization, and runs the recorder directly.
	if cmd.RecorderOpt.Background {
		if os.Getenv(daemonEnvKey) == "" {
			// The detached child's stderr is /dev/null, so surface the
			// cpufreq probe notice (if any) here, where the user sees it.
			recorder.ReportCpuFreqSupport(cmd.RecorderOpt, os.Stderr)
			// Parent: launch child and exit
			return cmd.launchDaemonChild()
		}
		// Child: continue to recording (don't print banner)
	} else if cmd.RecorderOpt.ReadyFd < 0 {
		// Suppress the human-readable banner when a ready fd is wired up: the
		// caller consumes the machine-readable ready event instead, and the
		// banner could corrupt stdout when the output is "-".
		fmt.Printf("[recording to %s]\n", cmd.RecorderOpt.Output)
	}

	// Direct API call - no conversion needed. Map the recorder's typed errors
	// onto the exit-code contract:
	//   0 - normal completion (timeout, stop, SIGINT/SIGTERM)
	//   1 - setup error (nothing written, e.g. output not creatable)
	//   2 - collection/write error (output possibly incomplete, e.g. ENOSPC)
	// The exit codes are applied here (rather than by returning to cobra, which
	// would always yield 1 and print usage) because these are runtime failures,
	// not usage errors.
	if err := recorder.RunWithOption(cmd.RecorderOpt); err != nil {
		var setupErr *recorder.SetupError
		var collErr *recorder.CollectionError
		switch {
		case errors.As(err, &setupErr):
			fmt.Fprintf(os.Stderr, "[ERROR] failed to start recording: %v\n", err)
			os.Exit(1)
		case errors.As(err, &collErr):
			fmt.Fprintf(os.Stderr, "[ERROR] recording failed: %v\n", err)
			os.Exit(2)
		default:
			return err
		}
	}
	return nil
}

// applyRubySpecificLogic applies minimal Ruby-specific logic (replaces convertCobraToRecorderOptions)
func (cmd *recordCommand) applyRubySpecificLogic() {
	// Convert DevsParts slice to comma-separated Disks string (only if needed)
	if len(cmd.RecorderOpt.DevsParts) > 0 {
		cmd.RecorderOpt.Disks = strings.Join(cmd.RecorderOpt.DevsParts, ",")
	}
	// Build the TargetDisks map so the direct-API path honors -d/--disk. Without
	// this, RunDirect receives a nil TargetDisks and records every device.
	cmd.RecorderOpt.TargetDisks = recorder.BuildTargetDisks(cmd.RecorderOpt.Disks)

	// Handle Ruby-specific logic (minimal processing)
	if cmd.NoGzip {
		cmd.RecorderOpt.Gzip = false
		// Strip .gz suffix from default output filename
		if strings.HasSuffix(cmd.RecorderOpt.Output, ".gz") {
			cmd.RecorderOpt.Output = strings.TrimSuffix(cmd.RecorderOpt.Output, ".gz")
		}
	}
	
	// Handle record interrupts (Ruby --record-intr vs Go --no-intr)
	if !cmd.RecordIntr {
		cmd.RecorderOpt.NoIntr = true
	}
}

// launchDaemonChild re-execs the current binary as a detached background process.
// The parent returns nil after launching the child; the caller should then exit.
func (cmd *recordCommand) launchDaemonChild() error {
	// Build argument list that mirrors the current invocation but with the
	// output path already resolved to absolute.
	args := []string{"record", "--background"}
	args = append(args, "--timeout", fmt.Sprintf("%g", cmd.RecorderOpt.Timeout.Seconds()))
	args = append(args, "--interval", fmt.Sprintf("%g", cmd.RecorderOpt.Interval.Seconds()))
	if cmd.RecorderOpt.StartDelay > 0 {
		args = append(args, "--start-delay", fmt.Sprintf("%g", cmd.RecorderOpt.StartDelay.Seconds()))
	}
	args = append(args, "-l", cmd.RecorderOpt.Output)
	if cmd.RecorderOpt.NoCPU {
		args = append(args, "--no-cpu")
	}
	if cmd.RecorderOpt.NoNet {
		args = append(args, "--no-net")
	}
	if cmd.RecorderOpt.NoMem {
		args = append(args, "--no-mem")
	}
	if cmd.RecorderOpt.NoCpuFreq {
		args = append(args, "--no-cpufreq")
	}
	if cmd.RecorderOpt.NoIntr || !cmd.RecordIntr {
		args = append(args, "--record-intr=false")
	}
	if cmd.RecorderOpt.NoIntervalBackoff {
		args = append(args, "--no-interval-backoff")
	}
	if cmd.NoGzip {
		args = append(args, "--no-gzip")
	}
	for _, d := range cmd.RecorderOpt.DevsParts {
		args = append(args, "-d", d)
	}
	// Forward metadata verbatim so background recordings keep their --meta values.
	for _, m := range cmd.RecorderOpt.MetaArgs {
		args = append(args, "--meta", m)
	}

	selfBin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to find own executable: %v", err)
	}

	child := exec.Command(selfBin, args...)
	child.Dir = "/"
	child.Env = append(os.Environ(), daemonEnvKey+"=1")
	// Detach stdin/stdout/stderr → /dev/null
	child.Stdin = nil
	child.Stdout = nil
	child.Stderr = nil
	// Create new process group / session so the child survives parent exit
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := child.Start(); err != nil {
		return fmt.Errorf("failed to start background process: %v", err)
	}

	// Parent is done — the child runs independently
	return nil
}


// newRecordCommand creates the record subcommand with direct cobra setting
func newRecordCommand() *cobra.Command {
	recCmd := newRecordCommandStruct()
	
	cmd := &cobra.Command{
		Use:   "record [options]",
		Short: "Record system performance information",
		Long:  `Record system performance information`,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// Validation moved to PreRunE for cobra integration
			return recCmd.validateOptions()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Direct execution - no parseArgs needed
			return recCmd.run()
		},
	}
	
	// Direct cobra flag setting to RecorderOption fields (no conversion needed)
	cmd.Flags().StringSliceVarP(&recCmd.RecorderOpt.DevsParts, "disk", "d", recCmd.RecorderOpt.DevsParts, 
		"Device name to be monitored (e.g. sda, sdb, md0, dm-1).")
	cmd.Flags().StringVarP(&recCmd.RecorderOpt.Output, "logfile", "l", recCmd.RecorderOpt.Output, 
		"Output file name")
	
	// Ruby-compatible duration setting (accepts both float64 seconds and duration format)
	cmd.Flags().VarP(&secondsDurationValue{target: &recCmd.RecorderOpt.Interval}, "interval", "i", 
		"Amount of time between each measurement report. Floating point is o.k.")
	cmd.Flags().VarP(&secondsDurationValue{target: &recCmd.RecorderOpt.StartDelay}, "start-delay", "s", 
		"Amount of wait time before starting measurement. Floating point is o.k.")
	cmd.Flags().VarP(&secondsDurationValue{target: &recCmd.RecorderOpt.Timeout}, "timeout", "t", 
		"Amount of measurement time. Floating point is o.k.")
	
	// Control flags (Ruby-specific)
	cmd.Flags().BoolVar(&recCmd.Kill, "kill", recCmd.Kill, 
		"Stop currently running perfmonger-record")
	cmd.Flags().BoolVar(&recCmd.Status, "status", recCmd.Status, 
		"Show currently running perfmonger-record status")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.Background, "background", recCmd.RecorderOpt.Background, 
		"Run in background")
	
	// Feature flags (direct setting to RecorderOption)
	cmd.Flags().BoolVar(&recCmd.RecordIntr, "record-intr", recCmd.RecordIntr, 
		"Record per core interrupts count (experimental)")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.NoCPU, "no-cpu", recCmd.RecorderOpt.NoCPU, 
		"Suppress recording CPU usage.")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.NoNet, "no-net", recCmd.RecorderOpt.NoNet, 
		"Suppress recording network usage")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.NoMem, "no-mem", recCmd.RecorderOpt.NoMem, 
		"Suppress recording memory usage")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.NoCpuFreq, "no-cpufreq", recCmd.RecorderOpt.NoCpuFreq,
		"Suppress recording per-core CPU frequency (recorded by default when cpufreq is available)")
	cmd.Flags().BoolVar(&recCmd.NoGzip, "no-gzip", recCmd.NoGzip, 
		"Do not save a logfile in gzipped format")
	cmd.Flags().BoolVar(&recCmd.RecorderOpt.NoIntervalBackoff, "no-interval-backoff", recCmd.RecorderOpt.NoIntervalBackoff,
		"Prevent interval to be set longer every after 100 records.")

	// C-embedding start/stop fd contract (incompatible with --background)
	cmd.Flags().IntVar(&recCmd.RecorderOpt.ReadyFd, "ready-fd", recCmd.RecorderOpt.ReadyFd,
		"Write a newline-terminated ready JSON event to this fd after the first sample, then close it")
	cmd.Flags().IntVar(&recCmd.RecorderOpt.StopFd, "stop-fd", recCmd.RecorderOpt.StopFd,
		"Stop recording gracefully when this fd reaches EOF (e.g. --stop-fd=0 for stdin)")

	// Metadata injection. StringArray (not StringSlice) is used so that a value
	// containing commas or other special characters is preserved verbatim as a
	// single key=value argument instead of being split on commas.
	cmd.Flags().StringArrayVar(&recCmd.RecorderOpt.MetaArgs, "meta", recCmd.RecorderOpt.MetaArgs,
		"Attach key=value metadata to the recording (repeatable; key and value are percent-encoded per RFC 3986)")

	// Debug flags
	cmd.Flags().BoolVarP(&recCmd.Verbose, "verbose", "v", recCmd.Verbose,
		"Verbose output")
	
	cmd.SetUsageTemplate(subCommandUsageTemplate)
	return cmd
}