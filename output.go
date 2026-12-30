package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"
)

const maxLeftover = 2 << 20

var outputDelay = 3 * time.Second

type stream struct {
	from io.ReadCloser
	to   io.Writer
}

func (s stream) copy(ctx context.Context, exited <-chan struct{}) {
	chunks := s.chunks()
	for running := true; running; {
		select {
		case chunk, open := <-chunks:
			if !open || !s.pass(chunk) {
				return
			}
		case <-exited:
			running = false
		}
	}

	deadline := time.Now().Add(outputDelay)
	patience, leftover := outputDelay, maxLeftover
	for patience > 0 && (leftover > 0 || time.Now().Before(deadline)) {
		asked := time.Now()
		select {
		case chunk, open := <-chunks:
			patience -= time.Since(asked)
			leftover -= len(chunk)
			if !open || !s.pass(chunk) {
				return
			}
		case <-time.After(patience):
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s stream) chunks() <-chan []byte {
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		buffer := make([]byte, 32<<10)
		for {
			n, err := s.from.Read(buffer)
			if n > 0 {
				chunks <- bytes.Clone(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	return chunks
}

func (s stream) pass(chunk []byte) bool {
	if _, err := s.to.Write(chunk); err != nil {
		_ = s.from.Close()
		return false
	}
	return true
}

type passOn struct{ file *os.File }

func (p passOn) Write(data []byte) (int, error) {
	if _, err := p.file.Write(data); errors.Is(err, syscall.EPIPE) {
		return 0, err
	}
	return len(data), nil
}
