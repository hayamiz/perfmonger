package perfmonger

import (
	"bufio"
	"compress/gzip"
	"io"
)

// NewPerfmongerLogReader returns a reader over a plain or gzip-compressed log
// stream. The caller should Close it to release the gzip decompressor; Close
// does not close source and does not validate the gzip trailer (that happens
// while reading to EOF).
func NewPerfmongerLogReader(source io.Reader) io.ReadCloser {
	var ret io.ReadCloser
	reader := bufio.NewReader(source)

	magic_numbers, e := reader.Peek(2)
	if e != nil {
		panic(e)
	}

	// check magic number
	if magic_numbers[0] == 0x1f && magic_numbers[1] == 0x8b {
		// gzipped gob input
		ret, e = gzip.NewReader(reader)
		if e != nil {
			panic(e)
		}
	} else {
		// plain gob input
		ret = io.NopCloser(reader)
	}

	return ret
}
