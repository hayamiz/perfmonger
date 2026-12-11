package perfmonger

import (
	"bytes"
	"compress/gzip"
	"encoding/gob"
	"errors"
	"io"
	"strings"
	"testing"
)

// gzipGobStream returns a gzip-compressed gob stream holding a few strings.
func gzipGobStream(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	enc := gob.NewEncoder(gz)
	for _, s := range []string{"alpha", "beta", "gamma"} {
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// decodeAll decodes strings until the first error and returns that error.
func decodeAll(r io.Reader) (int, error) {
	dec := gob.NewDecoder(r)
	n := 0
	for {
		var s string
		if err := dec.Decode(&s); err != nil {
			return n, err
		}
		n++
	}
}

func TestLogReaderIsCloseable(t *testing.T) {
	for name, data := range map[string][]byte{
		"gzip":  gzipGobStream(t),
		"plain": func() []byte { var b bytes.Buffer; _ = gob.NewEncoder(&b).Encode("x"); return b.Bytes() }(),
	} {
		r, err := NewPerfmongerLogReader(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := r.Close(); err != nil {
			t.Errorf("%s: Close() = %v", name, err)
		}
	}
}

func TestLogReaderValidGzipEndsWithEOF(t *testing.T) {
	r, err := NewPerfmongerLogReader(bytes.NewReader(gzipGobStream(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	n, derr := decodeAll(r)
	if derr != io.EOF || n != 3 {
		t.Fatalf("decoded %d values, err = %v; want 3 values and io.EOF", n, derr)
	}
}

// TestLogReaderCorruptGzipTrailerIsNotEOF pins that the gzip trailer is
// verified while reading (not on Close): a bad CRC or ISIZE surfaces as a
// decode error and never looks like a clean io.EOF.
func TestLogReaderCorruptGzipTrailerIsNotEOF(t *testing.T) {
	cases := map[string]int{
		"crc":   8, // first byte of the CRC32 field
		"isize": 4, // first byte of the ISIZE field
	}
	for name, offsetFromEnd := range cases {
		t.Run(name, func(t *testing.T) {
			data := gzipGobStream(t)
			data[len(data)-offsetFromEnd] ^= 0xff

			r, err := NewPerfmongerLogReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			_, err = decodeAll(r)
			if err == nil || err == io.EOF {
				t.Fatalf("err = %v; want a non-EOF error for a corrupt trailer", err)
			}
			if !errors.Is(err, gzip.ErrChecksum) {
				t.Errorf("err = %v; want gzip.ErrChecksum", err)
			}
		})
	}
}

func TestNewPerfmongerLogReaderShortInput(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":    {},
		"one byte": {0x1f},
	} {
		t.Run(name, func(t *testing.T) {
			var r io.ReadCloser
			var err error
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("NewPerfmongerLogReader panicked: %v", p)
					}
				}()
				r, err = NewPerfmongerLogReader(bytes.NewReader(data))
			}()
			if !errors.Is(err, ErrEmptyLog) {
				t.Fatalf("err = %v; want ErrEmptyLog", err)
			}
			if r != nil {
				t.Errorf("reader = %v; want nil on error", r)
			}
		})
	}
}

func TestNewPerfmongerLogReaderBadGzipHeader(t *testing.T) {
	// gzip magic number followed by nothing: the gzip header is incomplete.
	r, err := NewPerfmongerLogReader(bytes.NewReader([]byte{0x1f, 0x8b}))
	if err == nil {
		r.Close()
		t.Fatal("expected an error for a bad gzip header, got nil")
	}
	if errors.Is(err, ErrEmptyLog) {
		t.Errorf("err = %v; a bad gzip header is not ErrEmptyLog", err)
	}
	if !strings.Contains(err.Error(), "gzip") {
		t.Errorf("err = %v; want it to mention gzip", err)
	}
	// The underlying gzip error must stay reachable through the wrapping.
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v; want it to wrap io.ErrUnexpectedEOF", err)
	}
}

func TestNewPerfmongerLogReaderValidPlain(t *testing.T) {
	var b bytes.Buffer
	enc := gob.NewEncoder(&b)
	for _, s := range []string{"alpha", "beta"} {
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
	}
	r, err := NewPerfmongerLogReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	n, derr := decodeAll(r)
	if derr != io.EOF || n != 2 {
		t.Fatalf("decoded %d values, err = %v; want 2 values and io.EOF", n, derr)
	}
}
