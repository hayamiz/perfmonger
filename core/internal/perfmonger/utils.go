package perfmonger

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

// ErrEmptyLog is returned (wrapped) by NewPerfmongerLogReader when the source
// holds fewer than the 2 bytes needed to detect the stream format.
var ErrEmptyLog = errors.New("empty or truncated log file")

// NewPerfmongerLogReader returns a reader over a plain or gzip-compressed log
// stream. The caller should Close it to release the gzip decompressor; Close
// does not close source and does not validate the gzip trailer (that happens
// while reading to EOF). An input of fewer than 2 bytes yields an error that
// wraps ErrEmptyLog, and an invalid gzip header yields a wrapped gzip error.
func NewPerfmongerLogReader(source io.Reader) (io.ReadCloser, error) {
	var ret io.ReadCloser
	reader := bufio.NewReader(source)

	magic_numbers, e := reader.Peek(2)
	if e != nil {
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			return nil, fmt.Errorf("%w: need at least 2 bytes", ErrEmptyLog)
		}
		return nil, fmt.Errorf("read log header: %w", e)
	}

	// check magic number
	if magic_numbers[0] == 0x1f && magic_numbers[1] == 0x8b {
		// gzipped gob input
		ret, e = gzip.NewReader(reader)
		if e != nil {
			return nil, fmt.Errorf("open gzip stream: %w", e)
		}
	} else {
		// plain gob input
		ret = io.NopCloser(reader)
	}

	return ret, nil
}
