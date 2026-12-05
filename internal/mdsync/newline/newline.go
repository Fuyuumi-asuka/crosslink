// Package newline normalizes and restores line endings for mdsync.
// Compare, hash, merge, and base always use LF. Live files keep their
// existing style when written back; new files default to LF. Backups are
// raw copies and must not go through these helpers.
package newline

import "bytes"

// NormalizeLF converts CRLF and lone CR to LF. The input is not modified.
func NormalizeLF(data []byte) []byte {
	if len(data) == 0 {
		return data
	}
	out := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	out = bytes.ReplaceAll(out, []byte("\r"), []byte("\n"))
	return out
}

// IsCRLF reports whether data uses CRLF newlines (and no lone LF).
func IsCRLF(data []byte) bool {
	if !bytes.Contains(data, []byte("\r\n")) {
		return false
	}
	return !bytes.Contains(bytes.ReplaceAll(data, []byte("\r\n"), nil), []byte("\n"))
}

// Apply writes logical (LF) content using the original file's line endings
// when that side already existed. New files are written as LF.
func Apply(logical []byte, existed bool, original []byte) []byte {
	out := NormalizeLF(logical)
	if !existed {
		return out
	}
	if IsCRLF(original) {
		return bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out
}
