package update

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	logFilename          = "update.log"
	maxLogBytes    int64 = 256 << 10 // 256 KiB normal cap
	maxLogHardCap  int64 = 264 << 10 // +8 KiB reserve for final phase/err lines
	maxLogReadSize int64 = 64 << 10  // 64 KiB per incremental fetch
	maxLogLineLen        = 2048
)

// LogChunk is returned by GET /log?offset=N.
type LogChunk struct {
	ID         string `json:"id,omitempty"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	Size       int64  `json:"size"`
	Reset      bool   `json:"reset,omitempty"`
	Chunk      string `json:"chunk,omitempty"`
}

type updateLog struct {
	mu        sync.Mutex
	path      string
	size      int64
	truncated bool
}

func newUpdateLog(dir string) *updateLog {
	p := filepath.Join(dir, logFilename)
	var size int64
	if info, err := os.Stat(p); err == nil {
		size = info.Size()
	}
	return &updateLog{path: p, size: size}
}

func (l *updateLog) Reset() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.WriteFile(l.path, nil, 0600); err != nil {
		return err
	}
	l.size = 0
	l.truncated = false
	return nil
}

func (l *updateLog) Size() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size
}

func sanitizeLogText(text string) string {
	text = strings.ReplaceAll(text, "\r", " ")
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.ReplaceAll(text, "\t", " ")
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > maxLogLineLen {
		text = string(runes[:maxLogLineLen-1]) + "…"
	}
	return text
}

func (l *updateLog) Append(kind, text string) {
	text = sanitizeLogText(text)
	if text == "" {
		return
	}
	switch kind {
	case "phase", "info", "ok", "err":
	default:
		kind = "info"
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.size >= maxLogBytes {
		if !l.truncated {
			l.truncated = true
			l.appendRawLocked("info", "Output limit reached; further verbose lines omitted.")
		}
		if kind != "phase" && kind != "err" && kind != "ok" {
			return
		}
		if l.size >= maxLogHardCap {
			return
		}
	}
	l.appendRawLocked(kind, text)
}

func (l *updateLog) appendRawLocked(kind, text string) {
	line := fmt.Sprintf("%s\t%s\t%s\n", time.Now().Format("15:04:05"), kind, text)
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	n, _ := f.WriteString(line)
	_ = f.Close()
	l.size += int64(n)
}

func (l *updateLog) ReadChunk(id string, offset int64, limit int64) (LogChunk, error) {
	if limit <= 0 || limit > maxLogReadSize {
		limit = maxLogReadSize
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	f, err := os.Open(l.path)
	if os.IsNotExist(err) {
		return LogChunk{ID: id, Offset: 0, NextOffset: 0, Size: 0, Reset: offset > 0}, nil
	}
	if err != nil {
		return LogChunk{}, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return LogChunk{}, err
	}
	size := info.Size()
	l.size = size

	reset := false
	if offset < 0 {
		offset = 0
	}
	if offset > size {
		offset = 0
		reset = true
	}
	if offset == size {
		return LogChunk{ID: id, Offset: offset, NextOffset: offset, Size: size, Reset: reset}, nil
	}

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return LogChunk{}, err
	}
	toRead := size - offset
	if toRead > limit {
		toRead = limit
	}
	buf := make([]byte, toRead)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return LogChunk{}, err
	}
	buf = buf[:n]
	// Keep chunk aligned on line boundaries when more data follows so clients never split a line mid-UTF8.
	if offset+int64(len(buf)) < size {
		if idx := strings.LastIndexByte(string(buf), '\n'); idx >= 0 {
			buf = buf[:idx+1]
		}
	}
	return LogChunk{
		ID:         id,
		Offset:     offset,
		NextOffset: offset + int64(len(buf)),
		Size:       size,
		Reset:      reset,
		Chunk:      string(buf),
	}, nil
}
