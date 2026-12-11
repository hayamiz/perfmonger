package player

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/gob"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	ss "github.com/hayamiz/perfmonger/core/internal/perfmonger"
)

const sampleLog = "../../../../spec/data/busy100.pgr"

// failingWriter is an io.Writer that always returns an error on Write.
type failingWriter struct{}

var errWriteFailed = errors.New("write failed")

func (w *failingWriter) Write(p []byte) (int, error) {
	return 0, errWriteFailed
}

// TestWriteRecordSurfacesWriteError verifies that a failure from the underlying
// WriteString is surfaced (returned as a non-nil error) rather than being
// silently discarded due to inner-scope variable shadowing.
func TestWriteRecordSurfacesWriteError(t *testing.T) {
	// Use a tiny buffer so WriteString immediately flushes to the underlying
	// failing writer and the error is observed at WriteString time.
	out := bufio.NewWriterSize(&failingWriter{}, 1)

	err := writeRecord(out, "some json record")
	if err == nil {
		t.Fatalf("expected a non-nil error when the underlying write fails, got nil")
	}
}

func TestRunDirectMissingFileReturnsError(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = filepath.Join(t.TempDir(), "does-not-exist.pgr")

	var out bytes.Buffer
	err := runDirect(opt, &out)
	if err == nil {
		t.Fatal("expected an error for a missing log file, got nil")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error should wrap os.ErrNotExist, got: %v", err)
	}
}

func TestRunDirectGarbageFileReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garbage.pgr")
	garbage := []byte(strings.Repeat("this is not a gob stream\n", 20))
	if err := os.WriteFile(path, garbage, 0o644); err != nil {
		t.Fatal(err)
	}
	opt := NewPlayerOption()
	opt.Logfile = path

	var out bytes.Buffer
	err := runDirect(opt, &out)
	if err == nil {
		t.Fatal("expected a decode error for a garbage log file, got nil")
	}
	if out.Len() != 0 {
		t.Errorf("no output expected, got %q", out.String())
	}
}

func TestRunDirectTruncatedFileReturnsError(t *testing.T) {
	data, err := os.ReadFile(sampleLog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "truncated.pgr")
	if err := os.WriteFile(path, data[:len(data)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	opt := NewPlayerOption()
	opt.Logfile = path

	var out bytes.Buffer
	err = runDirect(opt, &out)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF, got: %v", err)
	}
}

func TestRunDirectValidLogSucceeds(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = sampleLog

	var out bytes.Buffer
	if err := runDirect(opt, &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Len() == 0 {
		t.Error("expected JSON output")
	}
}

type errWriter struct{ err error }

func (w *errWriter) Write(p []byte) (int, error) { return 0, w.err }

func TestRunDirectBrokenPipeIsCleanExit(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = sampleLog

	if err := runDirect(opt, &errWriter{err: syscall.EPIPE}); err != nil {
		t.Errorf("EPIPE should be a clean exit, got: %v", err)
	}
}

func TestRunDirectWriteFailureReturnsError(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = sampleLog

	if err := runDirect(opt, &errWriter{err: errWriteFailed}); !errors.Is(err, errWriteFailed) {
		t.Errorf("expected errWriteFailed, got: %v", err)
	}
}

func TestRunInvalidDiskOnlyRegexReturnsError(t *testing.T) {
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Run panicked on an invalid --disk-only regex: %v", r)
			}
		}()
		err = Run([]string{"--disk-only", "(", sampleLog})
	}()
	if err == nil {
		t.Fatal("expected an error for an invalid --disk-only regex, got nil")
	}
}

func TestRunDirectShortLogReturnsError(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":    {},
		"one byte": {0x00},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "short.pgr")
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			opt := NewPlayerOption()
			opt.Logfile = path

			var out bytes.Buffer
			err := runDirect(opt, &out)
			if !errors.Is(err, ss.ErrEmptyLog) {
				t.Fatalf("err = %v; want ErrEmptyLog", err)
			}
		})
	}
}

func TestRunDirectInvalidDiskOnlyReturnsError(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = sampleLog
	opt.DiskOnly = "("

	var out bytes.Buffer
	err := runDirect(opt, &out)
	if err == nil {
		t.Fatal("expected an error for an invalid DiskOnly regex, got nil")
	}
	if !strings.Contains(err.Error(), "invalid --disk-only regex") {
		t.Errorf("unexpected error message: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output, got %d bytes", out.Len())
	}
}

func TestRunDirectDiskOnlyFiltersDevices(t *testing.T) {
	cases := []struct {
		pattern string
		want    []string
	}{
		{"^sda1$", []string{"sda1"}},
		{"nomatch_zzz", []string{}},
	}
	for _, c := range cases {
		opt := NewPlayerOption()
		opt.Logfile = sampleLog
		opt.DiskOnly = c.pattern

		var out bytes.Buffer
		if err := runDirect(opt, &out); err != nil {
			t.Fatalf("%q: unexpected error: %v", c.pattern, err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) == 0 || lines[0] == "" {
			t.Fatalf("%q: expected output", c.pattern)
		}
		for _, line := range lines {
			var rec struct {
				Disk struct {
					Devices []string `json:"devices"`
				} `json:"disk"`
			}
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("%q: bad JSON: %v", c.pattern, err)
			}
			if strings.Join(rec.Disk.Devices, ",") != strings.Join(c.want, ",") {
				t.Errorf("%q: devices = %v, want %v", c.pattern, rec.Disk.Devices, c.want)
			}
		}
	}
}

func TestRunDirectCorruptGzipTrailerReturnsError(t *testing.T) {
	data, err := os.ReadFile(sampleLog + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	// The gzip trailer is CRC32 (4 bytes) followed by ISIZE (4 bytes).
	// Flip a CRC byte so the stream decodes but fails the checksum.
	data[len(data)-8] ^= 0xff
	path := filepath.Join(t.TempDir(), "badcrc.pgr.gz")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	opt := NewPlayerOption()
	opt.Logfile = path

	var out bytes.Buffer
	err = runDirect(opt, &out)
	if !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("expected gzip.ErrChecksum, got: %v", err)
	}
}

func TestRunWithOptionReturnsError(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = filepath.Join(t.TempDir(), "missing.pgr")
	if err := RunWithOption(opt); err == nil {
		t.Error("expected an error")
	}
}

// writeShiftedLog re-encodes the sample log with every record time moved by
// shift, so that two logs have different first-record baselines.
func writeShiftedLog(t *testing.T, shift time.Duration) string {
	t.Helper()
	f, err := os.Open(sampleLog)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := ss.NewPerfmongerLogReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	dec := gob.NewDecoder(r)

	path := filepath.Join(t.TempDir(), "shifted.pgr")
	outFile, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()
	enc := gob.NewEncoder(outFile)

	var cheader ss.CommonHeader
	var pheader ss.PlatformHeader
	if err := dec.Decode(&cheader); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&pheader); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(&cheader); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(&pheader); err != nil {
		t.Fatal(err)
	}
	for {
		var rec ss.StatRecord
		if err := dec.Decode(&rec); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		rec.Time = rec.Time.Add(shift)
		if err := enc.Encode(&rec); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func firstElapsedTime(t *testing.T, output string) float64 {
	t.Helper()
	line, _, _ := strings.Cut(output, "\n")
	var rec struct {
		ElapsedTime float64 `json:"elapsed_time"`
	}
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("invalid JSON line %q: %v", line, err)
	}
	return rec.ElapsedTime
}

// TestRunDirectConcurrentCallsKeepOwnBaseline checks that the elapsed_time
// baseline is per call. Run with -race: a shared baseline is a data race and
// makes the shifted log report an elapsed_time of about an hour.
func TestRunDirectConcurrentCallsKeepOwnBaseline(t *testing.T) {
	logs := []string{sampleLog, writeShiftedLog(t, time.Hour), writeShiftedLog(t, 2*time.Hour)}

	var want float64
	{
		opt := NewPlayerOption()
		opt.Logfile = sampleLog
		var out bytes.Buffer
		if err := runDirect(opt, &out); err != nil {
			t.Fatal(err)
		}
		want = firstElapsedTime(t, out.String())
	}

	for round := 0; round < 20; round++ {
		outputs := make([]bytes.Buffer, len(logs))
		errs := make([]error, len(logs))
		var wg sync.WaitGroup
		for i := range logs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				opt := NewPlayerOption()
				opt.Logfile = logs[i]
				errs[i] = runDirect(opt, &outputs[i])
			}(i)
		}
		wg.Wait()
		for i := range logs {
			if errs[i] != nil {
				t.Fatalf("log %d: %v", i, errs[i])
			}
			if got := firstElapsedTime(t, outputs[i].String()); got != want {
				t.Fatalf("round %d log %d: first elapsed_time = %v, want %v", round, i, got, want)
			}
		}
	}
}
