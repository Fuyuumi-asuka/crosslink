package syncer

import (
	"bytes"
	"fmt"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/newline"
)

// Conflict is one conflict region from merge3. Line numbers are 0-based and
// half-open in the normalized (LF) base.
type Conflict struct {
	BaseLo, BaseHi int
	Local          []string
	Remote         []string
}

// merge3 is an in-process 3-way merge. The three inputs are first normalized
// to LF. A clean merge returns the merged bytes and a nil conflict slice.
// Overlapping or adjacent changes that do not match produce conflict markers
// in the returned buffer: <<<<<<< local / ======= / >>>>>>> remote.
func merge3(base, local, remote []byte) ([]byte, []Conflict) {
	base = newline.NormalizeLF(base)
	local = newline.NormalizeLF(local)
	remote = newline.NormalizeLF(remote)
	bLines := splitLines(base)
	lLines := splitLines(local)
	rLines := splitLines(remote)
	out, confs := merge3Lines(bLines, lLines, rLines)
	return joinLines(out), confs
}

// MergeFile runs merge3 and reports whether any conflict region was found.
// The merged buffer contains conflict markers when conflict is true; callers
// write that only to a .conflict- file and leave both sides unchanged.
func MergeFile(local, base, remote []byte) (merged []byte, conflict bool, err error) {
	out, confs := merge3(base, local, remote)
	return out, len(confs) > 0, nil
}

// TwoWayConflict builds a conflict-marker document when there is no shared base
// (first sync, both sides exist and differ) or for a delete-vs-edit conflict.
func TwoWayConflict(leftLabel, left string, rightLabel, right string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "<<<<<<< %s\n", leftLabel)
	b.WriteString(left)
	if left != "" && !endsWithNL(left) {
		b.WriteByte('\n')
	}
	b.WriteString("=======\n")
	b.WriteString(right)
	if right != "" && !endsWithNL(right) {
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, ">>>>>>> %s\n", rightLabel)
	return b.Bytes()
}

func endsWithNL(s string) bool {
	return len(s) > 0 && s[len(s)-1] == '\n'
}

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			lines = append(lines, string(b[start:i+1]))
			start = i + 1
		}
	}
	if start < len(b) {
		lines = append(lines, string(b[start:]))
	}
	return lines
}

func joinLines(lines []string) []byte {
	if len(lines) == 0 {
		return []byte{}
	}
	n := 0
	for _, l := range lines {
		n += len(l)
	}
	buf := make([]byte, 0, n)
	for _, l := range lines {
		buf = append(buf, l...)
	}
	return buf
}

type hunk struct {
	a0, a1, b0, b1 int // half-open ranges: a is base, b is the other side
}

func merge3Lines(base, local, remote []string) ([]string, []Conflict) {
	lh := diffHunks(base, local)
	rh := diffHunks(base, remote)
	var out []string
	var confs []Conflict
	i, j := 0, 0
	pos := 0
	for i < len(lh) || j < len(rh) {
		if i < len(lh) && (j >= len(rh) || lh[i].a1 < rh[j].a0) {
			// local hunk completely before next remote hunk (not touching)
			if lh[i].a0 > pos {
				out = append(out, base[pos:lh[i].a0]...)
			}
			out = append(out, local[lh[i].b0:lh[i].b1]...)
			pos = lh[i].a1
			i++
			continue
		}
		if j < len(rh) && (i >= len(lh) || rh[j].a1 < lh[i].a0) {
			if rh[j].a0 > pos {
				out = append(out, base[pos:rh[j].a0]...)
			}
			out = append(out, remote[rh[j].b0:rh[j].b1]...)
			pos = rh[j].a1
			j++
			continue
		}
		// Overlapping or adjacent hunks: grow a window and emit a region.
		start := min(lh[i].a0, rh[j].a0)
		end := max(lh[i].a1, rh[j].a1)
		ii, jj := i, j
		for {
			grew := false
			for ii < len(lh) && lh[ii].a0 <= end && lh[ii].a1 >= start {
				if lh[ii].a0 < start {
					start = lh[ii].a0
					grew = true
				}
				if lh[ii].a1 > end {
					end = lh[ii].a1
					grew = true
				}
				ii++
				grew = true
				break
			}
			for jj < len(rh) && rh[jj].a0 <= end && rh[jj].a1 >= start {
				if rh[jj].a0 < start {
					start = rh[jj].a0
					grew = true
				}
				if rh[jj].a1 > end {
					end = rh[jj].a1
					grew = true
				}
				jj++
				grew = true
				break
			}
			// Also pull in a hunk that touches the window (adjacent).
			if ii < len(lh) && lh[ii].a0 <= end && lh[ii].a1 >= start {
				continue
			}
			if jj < len(rh) && rh[jj].a0 <= end && rh[jj].a1 >= start {
				continue
			}
			if !grew {
				break
			}
		}
		if start > pos {
			out = append(out, base[pos:start]...)
		}
		lPart := sliceOther(lh, local, start, end)
		rPart := sliceOther(rh, remote, start, end)
		if equalLines(lPart, rPart) {
			out = append(out, lPart...)
		} else {
			block, c := conflictBlock(start, end, lPart, rPart)
			out = append(out, block...)
			confs = append(confs, c)
		}
		pos = end
		i, j = ii, jj
	}
	if pos < len(base) {
		out = append(out, base[pos:]...)
	}
	return out, confs
}

func sliceOther(hunks []hunk, other []string, start, end int) []string {
	var out []string
	oidx := 0
	bidx := 0
	for _, h := range hunks {
		eq := h.a0 - bidx
		if start < h.a0 && end > bidx {
			from := max(start, bidx)
			to := min(end, h.a0)
			out = append(out, other[oidx+(from-bidx):oidx+(to-bidx)]...)
		}
		oidx += eq
		bidx = h.a0
		// Include this hunk if it overlaps or touches [start, end].
		if h.a0 <= end && h.a1 >= start {
			out = append(out, other[h.b0:h.b1]...)
		}
		oidx = h.b1
		bidx = h.a1
	}
	// trailing equal
	if bidx < len(other)+0 {
		// remaining equal lines: other[oidx:] corresponds to base[bidx:]
		// (caller passed `other` of the other side, length may not equal remaining base)
	}
	// trailing equal base[bidx:] <-> other[oidx:]
	if start < int(^uint(0)>>1) && end > bidx {
		from := max(start, bidx)
		to := end
		// number of trailing equal lines is len(other)-oidx, corresponding to some base tail
		avail := len(other) - oidx
		baseTail := avail // equal length
		_ = baseTail
		if from < bidx+avail {
			s := oidx + (from - bidx)
			e := oidx + (min(to, bidx+avail) - bidx)
			if s < e && s >= 0 && e <= len(other) {
				out = append(out, other[s:e]...)
			}
		}
	}
	return out
}

func conflictBlock(start, end int, local, remote []string) ([]string, Conflict) {
	c := Conflict{BaseLo: start, BaseHi: end, Local: append([]string(nil), local...), Remote: append([]string(nil), remote...)}
	var out []string
	out = append(out, "<<<<<<< local\n")
	out = append(out, ensureNL(local)...)
	out = append(out, "=======\n")
	out = append(out, ensureNL(remote)...)
	out = append(out, ">>>>>>> remote\n")
	return out, c
}

// ensureNL copies lines and, if the last line is non-empty and lacks a
// trailing newline, appends one so conflict markers stay on their own lines
// (matching git merge-file -p).
func ensureNL(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := append([]string(nil), lines...)
	last := out[len(out)-1]
	if last != "" && !endsWithNL(last) {
		out[len(out)-1] = last + "\n"
	}
	return out
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// diffHunks returns changed regions between a (base) and b (other) as half-open hunks.
func diffHunks(a, b []string) []hunk {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	// LCS DP. Markdown files are small; this is simple and exact.
	dp := make([][]int, n+1)
	for i := 0; i <= n; i++ {
		dp[i] = make([]int, m+1)
	}
	for i := 0; i < n; i++ {
		for j := 0; j < m; j++ {
			if a[i] == b[j] {
				dp[i+1][j+1] = dp[i][j] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i+1][j+1] = dp[i+1][j]
			} else {
				dp[i+1][j+1] = dp[i][j+1]
			}
		}
	}
	type edit struct {
		typ    byte
		ai, bi int
	} // typ: '=' 'd' 'i'
	var edits []edit
	i, j := n, m
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && a[i-1] == b[j-1] && dp[i][j] == dp[i-1][j-1]+1 {
			edits = append(edits, edit{'=', i - 1, j - 1})
			i--
			j--
			continue
		}
		if j > 0 && (i == 0 || dp[i][j-1] >= dp[i-1][j]) {
			edits = append(edits, edit{'i', i, j - 1})
			j--
			continue
		}
		if i > 0 {
			edits = append(edits, edit{'d', i - 1, j})
			i--
			continue
		}
	}
	// edits are in reverse; walk reversed to build hunks
	var hunks []hunk
	var cur hunk
	in := false
	// process from start of file: reverse edits
	for k := len(edits) - 1; k >= 0; k-- {
		e := edits[k]
		if e.typ == '=' {
			if in {
				hunks = append(hunks, cur)
				in = false
			}
			continue
		}
		if !in {
			// start a hunk at this edit
			if e.typ == 'd' {
				cur = hunk{a0: e.ai, a1: e.ai + 1, b0: e.bi, b1: e.bi}
			} else { // insert: a stays, b consumes e.bi
				cur = hunk{a0: e.ai, a1: e.ai, b0: e.bi, b1: e.bi + 1}
			}
			in = true
			continue
		}
		if e.typ == 'd' {
			cur.a1 = e.ai + 1
			cur.b1 = e.bi
		} else {
			cur.a1 = e.ai
			cur.b1 = e.bi + 1
		}
	}
	if in {
		hunks = append(hunks, cur)
	}
	return hunks
}
