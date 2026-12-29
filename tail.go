package main

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

// tail keeps the last limit bytes written to it. The job's stdout and stderr write to it at
// the same time.
type tail struct {
	limit int

	mu   sync.Mutex
	data []byte
	cut  bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - t.limit; extra > 0 {
		t.data = t.data[:copy(t.data, t.data[extra:])]
		t.cut = true
	}
	return len(p), nil
}

// bytes returns a copy of what was kept, without the rest of a character that was cut in two.
func (t *tail) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := t.data
	for i := 0; t.cut && i < utf8.UTFMax-1 && len(data) > 0 && !utf8.RuneStart(data[0]); i++ {
		data = data[1:]
	}
	return bytes.Clone(data)
}
