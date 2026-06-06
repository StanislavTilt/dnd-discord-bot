// Package logbuf — потокобезопасный кольцевой буфер логов. Реализует io.Writer,
// чтобы перехватывать весь вывод стандартного log и показывать его в админке.
package logbuf

import (
	"strings"
	"sync"
	"time"
)

// Entry — одна строка лога.
type Entry struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"` // "error" | "info"
	Text  string    `json:"text"`
}

// Buffer хранит последние N записей.
type Buffer struct {
	mu      sync.RWMutex
	entries []Entry
	max     int
}

// New создаёт буфер на max записей.
func New(max int) *Buffer {
	if max <= 0 {
		max = 500
	}
	return &Buffer{max: max}
}

// Write реализует io.Writer: каждая строка лога становится записью.
func (b *Buffer) Write(p []byte) (int, error) {
	text := strings.TrimRight(string(p), "\n")
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.add(line)
	}
	return len(p), nil
}

func (b *Buffer) add(line string) {
	e := Entry{At: time.Now(), Level: levelOf(line), Text: line}
	b.mu.Lock()
	b.entries = append(b.entries, e)
	if len(b.entries) > b.max {
		b.entries = b.entries[len(b.entries)-b.max:]
	}
	b.mu.Unlock()
}

// Entries возвращает последние n записей (новые сверху). n<=0 — все.
func (b *Buffer) Entries(n int) []Entry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]Entry, len(b.entries))
	copy(out, b.entries)
	// разворот: новые сверху
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// levelOf грубо определяет уровень по содержимому строки.
func levelOf(line string) string {
	low := strings.ToLower(line)
	for _, kw := range []string{"не удалось", "ошибк", "error", "fail", "⚠", "panic", "fatal"} {
		if strings.Contains(low, kw) {
			return "error"
		}
	}
	return "info"
}
