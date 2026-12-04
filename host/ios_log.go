// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"bytes"
	"sync"
)

// iosLineLogWriter splits byte streams from Go's standard logger into complete
// lines for Apple's unified logging system (os_log).
type iosLineLogWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	emit func(line string)
}

func newIOSLineLogWriter(emit func(line string)) *iosLineLogWriter {
	return &iosLineLogWriter{emit: emit}
}

func (w *iosLineLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	total := len(p)
	for len(p) > 0 {
		nl := bytes.IndexByte(p, '\n')
		if nl < 0 {
			_, _ = w.buf.Write(p)
			break
		}
		if w.buf.Len() > 0 {
			_, _ = w.buf.Write(p[:nl])
			w.send(w.buf.Bytes())
			w.buf.Reset()
		} else {
			w.send(p[:nl])
		}
		p = p[nl+1:]
	}
	return total, nil
}

func (w *iosLineLogWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() > 0 {
		w.send(w.buf.Bytes())
		w.buf.Reset()
	}
}

func (w *iosLineLogWriter) send(raw []byte) {
	if len(raw) > 0 && raw[len(raw)-1] == '\r' {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 || w.emit == nil {
		return
	}
	w.emit(string(raw))
}
