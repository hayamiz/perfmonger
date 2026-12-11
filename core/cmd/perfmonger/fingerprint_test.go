package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRunCommandAbsentIsNotRecorded verifies that a command that is not
// installed is returned as an error but not recorded in f.errors (ticket 0072).
func TestRunCommandAbsentIsNotRecorded(t *testing.T) {
	f := &fingerprintCommand{errors: []error{}}

	_, err := f.runCommand("perfmonger-nonexistent-command-xyz")
	if err == nil {
		t.Errorf("expected non-nil error for an absent command, got nil")
	}
	if len(f.errors) != 0 {
		t.Errorf("an absent command must not be recorded, got %v", f.errors)
	}
}

// TestRunCommandFailureIsRecorded verifies that a non-zero exit of an installed
// command is still recorded in f.errors and returned (ticket 0031).
func TestRunCommandFailureIsRecorded(t *testing.T) {
	f := &fingerprintCommand{errors: []error{}}

	_, err := f.runCommand("false")
	if err == nil {
		t.Errorf("expected non-nil error for a failing command, got nil")
	}
	if len(f.errors) != 1 {
		t.Errorf("expected the command error to be recorded in f.errors, got %d errors", len(f.errors))
	}
}

// TestRunCommandSucceeds verifies that a successful command returns output and no
// error, and does not pollute f.errors.
func TestRunCommandSucceeds(t *testing.T) {
	f := &fingerprintCommand{errors: []error{}}

	output, err := f.runCommand("true")
	if err != nil {
		t.Errorf("expected nil error for a successful command, got %v", err)
	}
	if len(f.errors) != 0 {
		t.Errorf("expected no recorded errors for a successful command, got %d", len(f.errors))
	}
	_ = output
}

func TestReadFileMissingIsNotRecorded(t *testing.T) {
	f := &fingerprintCommand{errors: []error{}}
	_, err := f.readFile(filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil {
		t.Fatal("expected an error for a missing file")
	}
	if len(f.errors) != 0 {
		t.Errorf("a missing file must not be recorded, got %v", f.errors)
	}
}

func TestReadFilePermissionDeniedIsNotRecorded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files regardless of mode")
	}
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("x"), 0000); err != nil {
		t.Fatal(err)
	}
	f := &fingerprintCommand{errors: []error{}}
	_, err := f.readFile(path)
	if err == nil {
		t.Fatal("expected a permission error")
	}
	if len(f.errors) != 0 {
		t.Errorf("a permission error must not be recorded, got %v", f.errors)
	}
}

func TestReadFileOtherErrorsAreRecorded(t *testing.T) {
	f := &fingerprintCommand{errors: []error{}}
	// Reading a directory fails with EISDIR, which is a real failure.
	_, err := f.readFile(t.TempDir())
	if err == nil {
		t.Fatal("expected an error when reading a directory")
	}
	if len(f.errors) != 1 {
		t.Errorf("expected 1 recorded error, got %d", len(f.errors))
	}
}

func TestReadFileSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ok")
	if err := os.WriteFile(path, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	f := &fingerprintCommand{errors: []error{}}
	content, err := f.readFile(path)
	if err != nil || string(content) != "hello" || len(f.errors) != 0 {
		t.Errorf("unexpected result: %q, %v, %v", content, err, f.errors)
	}
}
