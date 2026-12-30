package main

import (
	"bytes"
	"unicode/utf8"
)

type tail struct {
	limit  int
	writes chan []byte
	kept   chan []byte
}

func newTail(limit int) *tail {
	t := &tail{limit: limit, writes: make(chan []byte), kept: make(chan []byte, 1)}
	go t.keep()
	return t
}

func (t *tail) Write(p []byte) (int, error) {
	t.writes <- bytes.Clone(p)
	return len(p), nil
}

func (t *tail) finish() []byte {
	close(t.writes)
	return <-t.kept
}

func (t *tail) keep() {
	var data []byte
	cut := false
	for p := range t.writes {
		data = append(data, p...)
		if extra := len(data) - t.limit; extra > 0 {
			data = data[:copy(data, data[extra:])]
			cut = true
		}
	}
	for i := 0; cut && i < utf8.UTFMax-1 && len(data) > 0 && !utf8.RuneStart(data[0]); i++ {
		data = data[1:]
	}
	t.kept <- data
}
