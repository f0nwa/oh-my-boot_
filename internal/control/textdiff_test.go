package control

import (
	"strings"
	"testing"
)

func TestComputeUnifiedDiff(t *testing.T) {
	t.Run("identical", func(t *testing.T) {
		if diff := ComputeUnifiedDiff("a\nb\nc\n", "a\nb\nc\n", 3); len(diff) != 0 {
			t.Fatalf("expected nil diff for identical texts, got %+v", diff)
		}
	})

	t.Run("add_del_replace_with_context", func(t *testing.T) {
		oldText := strings.Join([]string{
			"line1", "line2", "line3", "line4", "old5", "line6", "line7", "line8", "line9", "line10",
		}, "\n")
		newText := strings.Join([]string{
			"line1", "line2", "line3", "line4", "new5a", "new5b", "line6", "line7", "line8", "line9", "line10",
		}, "\n")
		diff := ComputeUnifiedDiff(oldText, newText, 2)
		if len(diff) == 0 {
			t.Fatal("expected non-empty diff")
		}
		if diff[0].Type != "hunk" || !strings.HasPrefix(diff[0].Text, "@@ -3,5 +3,6 @@") {
			t.Fatalf("unexpected hunk header: %+v", diff[0])
		}
		var sawDel, sawAddA, sawAddB bool
		for _, l := range diff {
			if l.Type == "del" && l.Text == "old5" && l.OldLine == 5 {
				sawDel = true
			}
			if l.Type == "add" && l.Text == "new5a" && l.NewLine == 5 {
				sawAddA = true
			}
			if l.Type == "add" && l.Text == "new5b" && l.NewLine == 6 {
				sawAddB = true
			}
		}
		if !sawDel || !sawAddA || !sawAddB {
			t.Fatalf("missing expected diff lines: %+v", diff)
		}
	})

	t.Run("empty_to_nonempty", func(t *testing.T) {
		diff := ComputeUnifiedDiff("", "hello\nworld\n", 3)
		if len(diff) != 3 || diff[0].Type != "hunk" || diff[1].Type != "add" || diff[2].Type != "add" {
			t.Fatalf("unexpected diff from empty: %+v", diff)
		}
	})

	t.Run("split_text_lines_crlf", func(t *testing.T) {
		lines := SplitTextLines("a\r\nb\r\n")
		if len(lines) != 2 || lines[0].NewLine != 1 || lines[1].Text != "b" {
			t.Fatalf("unexpected split lines: %+v", lines)
		}
	})
}
