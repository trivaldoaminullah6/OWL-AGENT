package backend

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

type syntheticGiantLineReader struct {
	prefix    []byte
	giantLeft int64
	suffix    []byte
	posPrefix int
	posSuffix int
}

func (s *syntheticGiantLineReader) Read(p []byte) (int, error) {
	if s.posPrefix < len(s.prefix) {
		n := copy(p, s.prefix[s.posPrefix:])
		s.posPrefix += n
		return n, nil
	}
	if s.giantLeft > 0 {
		n := len(p)
		if int64(n) > s.giantLeft {
			n = int(s.giantLeft)
		}
		for i := 0; i < n; i++ {
			p[i] = 'a'
		}
		s.giantLeft -= int64(n)
		return n, nil
	}
	if s.posSuffix < len(s.suffix) {
		n := copy(p, s.suffix[s.posSuffix:])
		s.posSuffix += n
		return n, nil
	}
	return 0, io.EOF
}

func TestReadLimitedLineLargeValidAndOversized100MB(t *testing.T) {
	// 1. Valid line larger than default 64KB bufio buffer
	largeValid := `{"ok":true,"data":"` + strings.Repeat("z", 100*1024) + `"}` + "\n"
	br1 := bufio.NewReaderSize(strings.NewReader(largeValid), 64*1024)
	got1, err := ReadLimitedLine(br1, MaxLineBytes)
	if err != nil {
		t.Fatalf("unexpected err for 100KB line: %v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(got1), bytes.TrimSpace([]byte(largeValid))) {
		t.Fatalf("100KB line mismatch (len=%d)", len(got1))
	}

	// 2. 100 MB oversized NDJSON line followed by a valid JSON line must return ErrLineTooLong and recover cleanly
	r := &syntheticGiantLineReader{
		prefix:    []byte(`{"huge":"`),
		giantLeft: 100 << 20, // 100 MiB without allocating 100 MiB buffer
		suffix:    []byte("\"}\n" + `{"next":"recovered"}` + "\n"),
	}
	br2 := bufio.NewReaderSize(r, 64*1024)

	if _, err := ReadLimitedLine(br2, MaxLineBytes); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("expected ErrLineTooLong for 100MB line, got %v", err)
	}

	nextLine, err := ReadLimitedLine(br2, MaxLineBytes)
	if err != nil {
		t.Fatalf("expected recovery after ErrLineTooLong, got err=%v", err)
	}
	if strings.TrimSpace(string(nextLine)) != `{"next":"recovered"}` {
		t.Fatalf("unexpected next line after recovery: %q", string(nextLine))
	}
}
