package perfmonger

import (
	"bytes"
	"compress/gzip"
	"encoding/gob"
	"errors"
	"io"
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
		var r io.ReadCloser = NewPerfmongerLogReader(bytes.NewReader(data))
		if err := r.Close(); err != nil {
			t.Errorf("%s: Close() = %v", name, err)
		}
	}
}

func TestLogReaderValidGzipEndsWithEOF(t *testing.T) {
	r := NewPerfmongerLogReader(bytes.NewReader(gzipGobStream(t)))
	defer r.Close()

	n, err := decodeAll(r)
	if err != io.EOF || n != 3 {
		t.Fatalf("decoded %d values, err = %v; want 3 values and io.EOF", n, err)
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

			r := NewPerfmongerLogReader(bytes.NewReader(data))
			defer r.Close()

			_, err := decodeAll(r)
			if err == nil || err == io.EOF {
				t.Fatalf("err = %v; want a non-EOF error for a corrupt trailer", err)
			}
			if !errors.Is(err, gzip.ErrChecksum) {
				t.Errorf("err = %v; want gzip.ErrChecksum", err)
			}
		})
	}
}
