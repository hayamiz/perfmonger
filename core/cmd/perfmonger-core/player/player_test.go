package player

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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

func TestRunWithOptionReturnsError(t *testing.T) {
	opt := NewPlayerOption()
	opt.Logfile = filepath.Join(t.TempDir(), "missing.pgr")
	if err := RunWithOption(opt); err == nil {
		t.Error("expected an error")
	}
}
