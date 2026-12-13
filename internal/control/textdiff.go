package control

import (
	"fmt"
	"strings"
)

// TextDiffLine represents a single line in a unified diff or full-text view.
type TextDiffLine struct {
	Type    string `json:"type"` // "hunk", "ctx", "add", "del"
	OldLine int    `json:"old_line,omitempty"`
	NewLine int    `json:"new_line,omitempty"`
	Text    string `json:"text"`
}

func splitDiffLines(text string) []string {
	if text == "" {
		return nil
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// SplitTextLines formats full text into numbered context lines for the full-text viewer.
func SplitTextLines(text string) []TextDiffLine {
	lines := splitDiffLines(text)
	out := make([]TextDiffLine, len(lines))
	for i, l := range lines {
		out[i] = TextDiffLine{
			Type:    "ctx",
			NewLine: i + 1,
			Text:    l,
		}
	}
	return out
}

type diffOp struct {
	kind    byte // '=', '-', '+'
	oldLine int
	newLine int
	text    string
}

const maxMyersLines = 8000

// ComputeUnifiedDiff computes a line-by-line unified diff between oldText and newText
// using the Myers O(ND) algorithm on pure Go. Returns nil when both texts are identical.
func ComputeUnifiedDiff(oldText, newText string, contextLines int) []TextDiffLine {
	if contextLines < 0 {
		contextLines = 3
	}
	a := splitDiffLines(oldText)
	b := splitDiffLines(newText)
	if len(a) == len(b) {
		same := true
		for i := range a {
			if a[i] != b[i] {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}

	var ops []diffOp
	if len(a)+len(b) > maxMyersLines {
		ops = fallbackDiffOps(a, b)
	} else {
		ops = myersDiffOps(a, b)
	}
	return buildUnifiedHunks(ops, contextLines)
}

func fallbackDiffOps(a, b []string) []diffOp {
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	ops := make([]diffOp, 0, len(a)+len(b))
	for i := 0; i < prefix; i++ {
		ops = append(ops, diffOp{kind: '=', oldLine: i + 1, newLine: i + 1, text: a[i]})
	}
	for i := prefix; i < len(a)-suffix; i++ {
		ops = append(ops, diffOp{kind: '-', oldLine: i + 1, text: a[i]})
	}
	for j := prefix; j < len(b)-suffix; j++ {
		ops = append(ops, diffOp{kind: '+', newLine: j + 1, text: b[j]})
	}
	for k := 0; k < suffix; k++ {
		oi := len(a) - suffix + k
		nj := len(b) - suffix + k
		ops = append(ops, diffOp{kind: '=', oldLine: oi + 1, newLine: nj + 1, text: a[oi]})
	}
	return ops
}

func myersDiffOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	maxD := n + m
	if maxD == 0 {
		return nil
	}
	offset := maxD
	v := make([]int, 2*maxD+1)
	trace := make([][]int, 0, 32)

	foundD := -1
	for d := 0; d <= maxD; d++ {
		snap := make([]int, len(v))
		copy(snap, v)
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[k-1+offset] < v[k+1+offset]) {
				x = v[k+1+offset]
			} else {
				x = v[k-1+offset] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[k+offset] = x
			if x >= n && y >= m {
				foundD = d
				break
			}
		}
		if foundD >= 0 {
			break
		}
	}

	if foundD < 0 {
		return fallbackDiffOps(a, b)
	}

	var rev []diffOp
	x, y := n, m
	for d := foundD; d > 0; d-- {
		prev := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && prev[k-1+offset] < prev[k+1+offset]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := prev[prevK+offset]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, diffOp{kind: '=', oldLine: x + 1, newLine: y + 1, text: a[x]})
		}
		if x == prevX {
			y--
			rev = append(rev, diffOp{kind: '+', newLine: y + 1, text: b[y]})
		} else {
			x--
			rev = append(rev, diffOp{kind: '-', oldLine: x + 1, text: a[x]})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, diffOp{kind: '=', oldLine: x + 1, newLine: y + 1, text: a[x]})
	}

	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func buildUnifiedHunks(ops []diffOp, contextLines int) []TextDiffLine {
	type span struct{ start, end int }
	var spans []span
	for i, op := range ops {
		if op.kind == '=' {
			continue
		}
		s := i - contextLines
		if s < 0 {
			s = 0
		}
		e := i + contextLines + 1
		if e > len(ops) {
			e = len(ops)
		}
		if len(spans) > 0 && s <= spans[len(spans)-1].end {
			if e > spans[len(spans)-1].end {
				spans[len(spans)-1].end = e
			}
		} else {
			spans = append(spans, span{start: s, end: e})
		}
	}
	if len(spans) == 0 {
		return nil
	}

	var out []TextDiffLine
	for _, sp := range spans {
		oldStart, oldCount := 0, 0
		newStart, newCount := 0, 0
		for i := sp.start; i < sp.end; i++ {
			op := ops[i]
			if op.kind == '=' || op.kind == '-' {
				if oldStart == 0 {
					oldStart = op.oldLine
				}
				oldCount++
			}
			if op.kind == '=' || op.kind == '+' {
				if newStart == 0 {
					newStart = op.newLine
				}
				newCount++
			}
		}
		out = append(out, TextDiffLine{
			Type: "hunk",
			Text: fmt.Sprintf("@@ -%d,%d +%d,%d @@", oldStart, oldCount, newStart, newCount),
		})
		for i := sp.start; i < sp.end; i++ {
			op := ops[i]
			t := "ctx"
			if op.kind == '+' {
				t = "add"
			} else if op.kind == '-' {
				t = "del"
			}
			out = append(out, TextDiffLine{
				Type:    t,
				OldLine: op.oldLine,
				NewLine: op.newLine,
				Text:    op.text,
			})
		}
	}
	return out
}
