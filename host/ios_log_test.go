// Copyright (c) 2026 Neomantra Corp.

package nt3dhost

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

// iosLineLogWriter buffers partial writes, splits multi-line chunks, strips
// trailing line endings, flushes an unterminated trailing line, and is safe
// for concurrent writes from multiple goroutines.
func TestIOSLineLogWriterSplitsAndFlushesLines(t *testing.T) {
	var (
		mu    sync.Mutex
		lines []string
	)
	w := newIOSLineLogWriter(func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	})

	if _, err := w.Write([]byte("first ")); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("partial write emitted %q prematurely", lines)
	}
	if _, err := w.Write([]byte("line\r\nsecond line\n\nthird")); err != nil {
		t.Fatal(err)
	}
	if got, want := lines, []string{"first line", "second line"}; !slices.Equal(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
	w.Flush()
	if got, want := lines, []string{"first line", "second line", "third"}; !slices.Equal(got, want) {
		t.Fatalf("after Flush, lines = %q, want %q", got, want)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				_, _ = fmt.Fprintf(w, "goroutine %d item %d\n", id, i)
			}
		}(g)
	}
	wg.Wait()
	if len(lines) != 3+8*25 {
		t.Fatalf("concurrent writes produced %d lines, want %d", len(lines), 3+8*25)
	}
}
