package backend

import (
	"bufio"
	"errors"
)

// ErrLineTooLong is returned when an NDJSON line exceeds MaxLineBytes.
var ErrLineTooLong = errors.New("acp: baris melebihi batas")

// MaxLineBytes bounds a single NDJSON message line to 32 MiB.
const MaxLineBytes = 32 << 20

// ReadLimitedLine reads up to '\n' from r without exceeding max bytes.
// When a line exceeds max bytes, the remainder of that line is drained and
// ErrLineTooLong is returned so callers can continue reading the next line.
func ReadLimitedLine(r *bufio.Reader, max int) ([]byte, error) {
	if max <= 0 {
		max = MaxLineBytes
	}
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > max {
			for err == bufio.ErrBufferFull {
				_, err = r.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
				if err.Error() == "EOF" {
					return nil, ErrLineTooLong
				}
				return nil, err
			}
			return nil, ErrLineTooLong
		}
		if len(chunk) > 0 {
			line = append(line, chunk...)
		}
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}
