package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"owl-agent/internal/backend"
	"owl-agent/internal/debuglog"
)

var ErrLineTooLong = backend.ErrLineTooLong

const MaxLineBytes = backend.MaxLineBytes

// Transport handles line-delimited JSON-RPC (NDJSON) over stdio pipes.
// It uses bufio.Reader.ReadBytes('\n') rather than bufio.Scanner to support
// lines larger than 64KB (such as session/load replays and large tool diffs).
type Transport struct {
	r   *bufio.Reader
	w   io.Writer
	wMu sync.Mutex
	log *debuglog.Logger
}

// NewTransport constructs an NDJSON Transport.
func NewTransport(r io.Reader, w io.Writer, log *debuglog.Logger) *Transport {
	return &Transport{
		r:   bufio.NewReaderSize(r, 64*1024),
		w:   w,
		log: log,
	}
}

// ReadMessage reads and decodes the next non-empty JSON-RPC message line.
func (t *Transport) ReadMessage() (*RPCMessage, error) {
	for {
		line, err := backend.ReadLimitedLine(t.r, MaxLineBytes)
		if errors.Is(err, ErrLineTooLong) {
			if t.log != nil {
				t.log.Log("WARN", err.Error())
			}
			return nil, ErrLineTooLong
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if t.log != nil {
				t.log.Log("IN", string(trimmed))
			}
			var msg RPCMessage
			if uerr := json.Unmarshal(trimmed, &msg); uerr != nil {
				return nil, fmt.Errorf("decode json-rpc line: %w (raw: %s)", uerr, truncateRaw(trimmed, 240))
			}
			return &msg, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// WriteJSON marshals v as a single-line JSON-RPC frame terminated by '\n'.
func (t *Transport) WriteJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal json-rpc message: %w", err)
	}
	if t.log != nil {
		t.log.Log("OUT", string(data))
	}
	frame := append(data, '\n')
	t.wMu.Lock()
	defer t.wMu.Unlock()
	_, err = t.w.Write(frame)
	return err
}

func truncateRaw(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + "..."
}
