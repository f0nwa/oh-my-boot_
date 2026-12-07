package update

import (
	"strings"
	"testing"
)

func TestUpdateLogAppendReadResetAndLimit(t *testing.T) {
	dir := t.TempDir()
	l := newUpdateLog(dir)

	if l.Size() != 0 {
		t.Fatalf("initial size = %d, want 0", l.Size())
	}
	l.Append("phase", "Проверка архива")
	l.Append("info", "line 1\twith\ttabs\nand\rnewline")
	l.Append("err", "something failed")

	chunk1, err := l.ReadChunk("op-1", 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if chunk1.Reset || chunk1.Offset != 0 || chunk1.NextOffset != chunk1.Size || chunk1.Size == 0 {
		t.Fatalf("unexpected chunk1: %+v", chunk1)
	}
	if !strings.Contains(chunk1.Chunk, "\tphase\tПроверка архива\n") {
		t.Fatalf("missing phase line in %q", chunk1.Chunk)
	}
	if !strings.Contains(chunk1.Chunk, "\tinfo\tline 1 with tabs and newline\n") {
		t.Fatalf("sanitization failed in %q", chunk1.Chunk)
	}
	if !strings.Contains(chunk1.Chunk, "\terr\tsomething failed\n") {
		t.Fatalf("missing err line in %q", chunk1.Chunk)
	}

	// Incremental read at current end returns empty chunk.
	empty, err := l.ReadChunk("op-1", chunk1.NextOffset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Chunk != "" || empty.Reset || empty.NextOffset != chunk1.NextOffset {
		t.Fatalf("expected empty incremental read, got %+v", empty)
	}

	// Append one more line and read incrementally.
	l.Append("ok", "done")
	chunk2, err := l.ReadChunk("op-1", chunk1.NextOffset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if chunk2.Reset || !strings.Contains(chunk2.Chunk, "\tok\tdone\n") {
		t.Fatalf("unexpected incremental chunk2: %+v", chunk2)
	}

	// Resetting log causes stale offset > size to report Reset=true from 0.
	if err := l.Reset(); err != nil {
		t.Fatal(err)
	}
	l.Append("phase", "new run")
	afterReset, err := l.ReadChunk("op-2", chunk2.NextOffset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !afterReset.Reset || afterReset.Offset != 0 || !strings.Contains(afterReset.Chunk, "new run") {
		t.Fatalf("expected reset chunk, got %+v", afterReset)
	}

	// Size limit stops verbose info lines but still accepts final err lines up to hard cap.
	if err := l.Reset(); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("a", 1500)
	for range 250 {
		l.Append("info", big)
	}
	sizeBeforeErr := l.Size()
	if sizeBeforeErr < maxLogBytes || sizeBeforeErr > maxLogHardCap {
		t.Fatalf("size after flood = %d, want in [%d, %d]", sizeBeforeErr, maxLogBytes, maxLogHardCap)
	}
	l.Append("err", "final fatal error")
	if l.Size() <= sizeBeforeErr {
		t.Fatalf("expected err line to be accepted in hard-cap reserve")
	}
}
