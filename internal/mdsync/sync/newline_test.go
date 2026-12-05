package syncer

import "testing"

func TestSameAndHashIgnoreLineEndings(t *testing.T) {
	crlf := []byte("hello\r\nworld\r\n")
	lf := []byte("hello\nworld\n")
	if !same(crlf, lf) {
		t.Fatal("same should treat CRLF and LF as equal")
	}
	if ShortHash(crlf, true) != ShortHash(lf, true) {
		t.Fatalf("hashes should match: %s vs %s", ShortHash(crlf, true), ShortHash(lf, true))
	}
	if ShortHash(crlf, true) == ShortHash([]byte("hello\nworld"), true) {
		t.Fatal("missing final newline should not hash the same")
	}
}
