package plotformatter

import (
	"bufio"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ss "github.com/hayamiz/perfmonger/core/internal/perfmonger"
)

// findRepoRoot walks up from the current directory to locate the repository
// root (identified by the presence of a go.mod / spec directory).
func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd failed: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "spec", "data", "busy100.pgr")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate repository root from working directory")
		}
		dir = parent
	}
}

// TestRunPlotFormatClosesTmpFilesOnce verifies that each disk_dat / cpu_dat
// temp file is closed exactly once during runPlotFormat. A double-close is an
// FD-reuse hazard (the second Close could close an unrelated, recycled fd).
func TestRunPlotFormatClosesTmpFilesOnce(t *testing.T) {
	root := findRepoRoot(t)
	pgr := filepath.Join(root, "spec", "data", "busy100.pgr")

	// Count how many times each *os.File is closed via the temp-file close
	// seam used by runPlotFormat.
	closeCounts := map[*os.File]int{}
	orig := closeTmpFile
	closeTmpFile = func(f *os.File) error {
		closeCounts[f]++
		return orig(f)
	}
	defer func() { closeTmpFile = orig }()

	tmpDir := t.TempDir()
	opt := &CmdOption{
		DiskFile:       filepath.Join(tmpDir, "disk.dat"),
		CpuFile:        filepath.Join(tmpDir, "cpu.dat"),
		MemFile:        filepath.Join(tmpDir, "mem.dat"),
		PerfmongerFile: pgr,
	}

	_, err := runPlotFormat(opt)
	if err != nil {
		t.Fatalf("runPlotFormat failed: %v", err)
	}

	if len(closeCounts) == 0 {
		t.Fatalf("expected at least one temp file to be closed via the close seam")
	}

	for f, n := range closeCounts {
		if n != 1 {
			t.Errorf("temp file %q closed %d times, want exactly 1", f.Name(), n)
		}
	}
}

// TestRunPlotFormatNilCpuReturnsError verifies that a malformed log whose first
// record has a nil Cpu field yields a clean error instead of a nil-pointer
// dereference panic. StatRecord.Cpu is a *CpuStat, so a partially-written log
// can decode into a record with Cpu == nil.
func TestRunPlotFormatNilCpuReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "nil-cpu.pgr")

	// Write a valid header pair followed by a first record with a nil Cpu.
	f, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	enc := gob.NewEncoder(f)
	if err := enc.Encode(&ss.CommonHeader{StartTime: time.Now()}); err != nil {
		t.Fatalf("encode common header: %v", err)
	}
	if err := enc.Encode(&ss.PlatformHeader{}); err != nil {
		t.Fatalf("encode platform header: %v", err)
	}
	// First record: Cpu is left nil.
	if err := enc.Encode(&ss.StatRecord{Time: time.Now()}); err != nil {
		t.Fatalf("encode record: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close log: %v", err)
	}

	opt := &CmdOption{
		DiskFile:       filepath.Join(tmpDir, "disk.dat"),
		CpuFile:        filepath.Join(tmpDir, "cpu.dat"),
		MemFile:        filepath.Join(tmpDir, "mem.dat"),
		PerfmongerFile: logPath,
	}

	_, err = runPlotFormat(opt)
	if err == nil {
		t.Fatalf("runPlotFormat returned nil error for a record with nil Cpu")
	}
}

// TestRunPlotFormatPropagatesFlushError verifies that when a bufio.Writer.Flush
// fails (e.g. underlying I/O error / full disk), runPlotFormat surfaces the
// error instead of silently dropping the buffered data and returning nil.
func TestRunPlotFormatPropagatesFlushError(t *testing.T) {
	root := findRepoRoot(t)
	pgr := filepath.Join(root, "spec", "data", "busy100.pgr")

	wantErr := fmt.Errorf("injected flush failure")
	orig := flushWriter
	flushWriter = func(w *bufio.Writer) error {
		return wantErr
	}
	defer func() { flushWriter = orig }()

	tmpDir := t.TempDir()
	opt := &CmdOption{
		DiskFile:       filepath.Join(tmpDir, "disk.dat"),
		CpuFile:        filepath.Join(tmpDir, "cpu.dat"),
		MemFile:        filepath.Join(tmpDir, "mem.dat"),
		PerfmongerFile: pgr,
	}

	_, err := runPlotFormat(opt)
	if err == nil {
		t.Fatalf("runPlotFormat returned nil error despite a failing Flush")
	}
	if !strings.Contains(err.Error(), wantErr.Error()) {
		t.Errorf("error %q does not wrap the underlying flush error %q", err, wantErr)
	}
}

// listPerfmongerTmpFiles returns the perfmonger-* temp files left in dir.
func listPerfmongerTmpFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "perfmonger-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// TestRunPlotFormatRemovesTmpFilesOnFlushError verifies that the temp files
// created while formatting are removed when runPlotFormat returns early
// through an injected flush failure.
func TestRunPlotFormatRemovesTmpFilesOnFlushError(t *testing.T) {
	root := findRepoRoot(t)
	pgr := filepath.Join(root, "spec", "data", "busy100.pgr")

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	orig := flushWriter
	flushWriter = func(w *bufio.Writer) error {
		return fmt.Errorf("injected flush failure")
	}
	defer func() { flushWriter = orig }()

	outDir := t.TempDir()
	opt := &CmdOption{
		DiskFile:       filepath.Join(outDir, "disk.dat"),
		CpuFile:        filepath.Join(outDir, "cpu.dat"),
		MemFile:        filepath.Join(outDir, "mem.dat"),
		PerfmongerFile: pgr,
	}
	if _, err := runPlotFormat(opt); err == nil {
		t.Fatal("expected an error from the injected flush failure")
	}
	if left := listPerfmongerTmpFiles(t, tmpDir); len(left) != 0 {
		t.Errorf("temp files leaked after a flush error: %v", left)
	}
}

// TestRunPlotFormatRemovesTmpFilesOnDecodeError verifies that a log cut off in
// the middle of a record makes runPlotFormat return an error (not panic) and
// that the temp files created before the failure are removed.
func TestRunPlotFormatRemovesTmpFilesOnDecodeError(t *testing.T) {
	root := findRepoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "spec", "data", "busy100.pgr"))
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	logPath := filepath.Join(outDir, "truncated.pgr")
	if err := os.WriteFile(logPath, data[:len(data)-20], 0o644); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	opt := &CmdOption{
		DiskFile:       filepath.Join(outDir, "disk.dat"),
		CpuFile:        filepath.Join(outDir, "cpu.dat"),
		MemFile:        filepath.Join(outDir, "mem.dat"),
		PerfmongerFile: logPath,
	}

	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("runPlotFormat panicked on a truncated log: %v", r)
			}
		}()
		_, runErr = runPlotFormat(opt)
	}()
	if runErr == nil {
		t.Fatal("expected an error for the truncated log, got nil")
	}
	if !strings.Contains(runErr.Error(), "decode record") {
		t.Errorf("expected a decode error, got: %v", runErr)
	}

	if left := listPerfmongerTmpFiles(t, tmpDir); len(left) != 0 {
		t.Errorf("temp files leaked after a decode error: %v", left)
	}
}

// TestRunPlotFormatUncreatableOutputReturnsError verifies that an output file
// that cannot be created yields an error instead of a panic, for each of the
// three data files.
func TestRunPlotFormatUncreatableOutputReturnsError(t *testing.T) {
	root := findRepoRoot(t)
	logPath := filepath.Join(root, "spec", "data", "busy100.pgr")

	for _, which := range []string{"cpu", "mem", "disk"} {
		t.Run(which, func(t *testing.T) {
			outDir := t.TempDir()
			tmpDir := t.TempDir()
			t.Setenv("TMPDIR", tmpDir)

			opt := &CmdOption{
				DiskFile:       filepath.Join(outDir, "disk.dat"),
				CpuFile:        filepath.Join(outDir, "cpu.dat"),
				MemFile:        filepath.Join(outDir, "mem.dat"),
				PerfmongerFile: logPath,
			}
			bad := filepath.Join(outDir, "no-such-dir", "x.dat")
			switch which {
			case "cpu":
				opt.CpuFile = bad
			case "mem":
				opt.MemFile = bad
			case "disk":
				opt.DiskFile = bad
			}

			var runErr error
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("runPlotFormat panicked: %v", r)
					}
				}()
				_, runErr = runPlotFormat(opt)
			}()
			if runErr == nil {
				t.Fatal("expected an error for an uncreatable output file, got nil")
			}
			if left := listPerfmongerTmpFiles(t, tmpDir); len(left) != 0 {
				t.Errorf("temp files leaked: %v", left)
			}
		})
	}
}

// TestRunPlotFormatTmpFileCreateFailureReturnsError verifies that a failure to
// create a per-device temp file is returned as an error.
func TestRunPlotFormatTmpFileCreateFailureReturnsError(t *testing.T) {
	root := findRepoRoot(t)
	outDir := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(outDir, "no-such-tmpdir"))

	opt := &CmdOption{
		DiskFile:       filepath.Join(outDir, "disk.dat"),
		CpuFile:        filepath.Join(outDir, "cpu.dat"),
		MemFile:        filepath.Join(outDir, "mem.dat"),
		PerfmongerFile: filepath.Join(root, "spec", "data", "busy100.pgr"),
	}
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("runPlotFormat panicked: %v", r)
			}
		}()
		_, runErr = runPlotFormat(opt)
	}()
	if runErr == nil || !strings.Contains(runErr.Error(), "create temp file") {
		t.Fatalf("expected a temp file creation error, got: %v", runErr)
	}
}

// writeCraftedLog writes a gob log made of the two headers and the given
// records, and returns a CmdOption that formats it into a fresh directory.
func writeCraftedLog(t *testing.T, recs ...*ss.StatRecord) *CmdOption {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "crafted.pgr")
	f, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	enc := gob.NewEncoder(f)
	if err := enc.Encode(&ss.CommonHeader{StartTime: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(&ss.PlatformHeader{}); err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return &CmdOption{
		DiskFile:       filepath.Join(dir, "disk.dat"),
		CpuFile:        filepath.Join(dir, "cpu.dat"),
		MemFile:        filepath.Join(dir, "mem.dat"),
		PerfmongerFile: logPath,
	}
}

// runNoPanic runs runPlotFormat and fails the test if it panics.
func runNoPanic(t *testing.T, opt *CmdOption) error {
	t.Helper()
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("runPlotFormat panicked: %v", r)
			}
		}()
		_, runErr = runPlotFormat(opt)
	}()
	return runErr
}

// TestRunPlotFormatDiskUsageErrorReturnsError verifies that a disk usage
// computation failure (here: records without any disk entry) is returned as an
// error instead of a panic.
func TestRunPlotFormatDiskUsageErrorReturnsError(t *testing.T) {
	t0 := time.Now()
	opt := writeCraftedLog(t,
		&ss.StatRecord{Time: t0, Cpu: &ss.CpuStat{}, Disk: &ss.DiskStat{}},
		&ss.StatRecord{Time: t0.Add(time.Second), Cpu: &ss.CpuStat{}, Disk: &ss.DiskStat{}},
	)
	err := runNoPanic(t, opt)
	if err == nil || !strings.Contains(err.Error(), "compute disk usage") {
		t.Fatalf("expected a disk usage error, got: %v", err)
	}
}

// TestRunPlotFormatCpuUsageErrorReturnsError verifies that a CPU usage
// computation failure (here: a CPU time counter that goes backwards) is
// returned as an error instead of a panic.
func TestRunPlotFormatCpuUsageErrorReturnsError(t *testing.T) {
	t0 := time.Now()
	disk := func() *ss.DiskStat {
		return &ss.DiskStat{Entries: []*ss.DiskStatEntry{{Name: "sda"}}}
	}
	opt := writeCraftedLog(t,
		&ss.StatRecord{Time: t0, Disk: disk(),
			Cpu: &ss.CpuStat{All: ss.CpuCoreStat{User: 1000}}},
		&ss.StatRecord{Time: t0.Add(time.Second), Disk: disk(),
			Cpu: &ss.CpuStat{}},
	)
	err := runNoPanic(t, opt)
	if err == nil || !strings.Contains(err.Error(), "compute cpu usage") {
		t.Fatalf("expected a cpu usage error, got: %v", err)
	}
}

// TestRunPlotFormatPerFileTmpErrorsReturnError verifies that failures to
// create or read back the per-device and per-core temp files are returned as
// errors, for each kind of temp file.
func TestRunPlotFormatPerFileTmpErrorsReturnError(t *testing.T) {
	root := findRepoRoot(t)
	pgr := filepath.Join(root, "spec", "data", "busy100.pgr")
	isCore := func(name string) bool {
		return strings.HasPrefix(filepath.Base(name), "perfmonger-core")
	}
	isMem := func(name string) bool {
		return strings.HasPrefix(filepath.Base(name), "perfmonger-mem")
	}
	injected := fmt.Errorf("injected failure")

	cases := []struct {
		name string
		fail func(name string) bool // true: fail for this temp file
		read bool                   // inject into the read seam
		want string
	}{
		{"create cpu", isCore, false, "create temp file for cpu core"},
		{"create disk", func(n string) bool { return !isCore(n) && !isMem(n) }, false, "create temp file for disk"},
		{"read cpu", isCore, true, "read cpu temp file"},
		{"read disk", func(n string) bool { return !isCore(n) && !isMem(n) }, true, "read disk temp file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			origCreate, origRead := createTmpFile, readTmpFile
			defer func() { createTmpFile, readTmpFile = origCreate, origRead }()
			if c.read {
				readTmpFile = func(path string) ([]byte, error) {
					if c.fail(path) {
						return nil, injected
					}
					return origRead(path)
				}
			} else {
				createTmpFile = func(dir, pattern string) (*os.File, error) {
					if c.fail(pattern) {
						return nil, injected
					}
					return origCreate(dir, pattern)
				}
			}

			tmpDir := t.TempDir()
			t.Setenv("TMPDIR", tmpDir)
			outDir := t.TempDir()
			opt := &CmdOption{
				DiskFile:       filepath.Join(outDir, "disk.dat"),
				CpuFile:        filepath.Join(outDir, "cpu.dat"),
				MemFile:        filepath.Join(outDir, "mem.dat"),
				PerfmongerFile: pgr,
			}
			err := runNoPanic(t, opt)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("expected an error containing %q, got: %v", c.want, err)
			}
			if left := listPerfmongerTmpFiles(t, tmpDir); len(left) != 0 {
				t.Errorf("temp files leaked: %v", left)
			}
		})
	}
}

// TestRunPlotFormatEmptyLogWrapsErrEmptyLog verifies that the error for a
// 0-byte log keeps the ErrEmptyLog sentinel reachable through errors.Is.
func TestRunPlotFormatEmptyLogWrapsErrEmptyLog(t *testing.T) {
	outDir := t.TempDir()
	logPath := filepath.Join(outDir, "empty.pgr")
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	opt := &CmdOption{
		DiskFile:       filepath.Join(outDir, "disk.dat"),
		CpuFile:        filepath.Join(outDir, "cpu.dat"),
		MemFile:        filepath.Join(outDir, "mem.dat"),
		PerfmongerFile: logPath,
	}
	err := runNoPanic(t, opt)
	if !errors.Is(err, ss.ErrEmptyLog) {
		t.Fatalf("err = %v; want ErrEmptyLog", err)
	}
}
