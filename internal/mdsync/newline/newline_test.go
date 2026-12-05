package newline

import "testing"

func TestNormalizeLF(t *testing.T) {
	in := []byte("a\r\nb\r\n")
	got := NormalizeLF(in)
	if string(got) != "a\nb\n" {
		t.Fatalf("got %q", got)
	}
	if string(in) != "a\r\nb\r\n" {
		t.Fatal("NormalizeLF must not mutate the input")
	}
	if string(NormalizeLF([]byte("a\nb\n"))) != "a\nb\n" {
		t.Fatal("LF should stay LF")
	}
}

func TestApplyNewFileIsLF(t *testing.T) {
	got := Apply([]byte("a\r\nb\n"), false, nil)
	if string(got) != "a\nb\n" {
		t.Fatalf("new file should be LF, got %q", got)
	}
}

func TestApplyPreservesCRLF(t *testing.T) {
	orig := []byte("old\r\n")
	got := Apply([]byte("new\nline\n"), true, orig)
	if string(got) != "new\r\nline\r\n" {
		t.Fatalf("got %q", got)
	}
}

func TestApplyPreservesLF(t *testing.T) {
	orig := []byte("old\n")
	got := Apply([]byte("new\r\nline\r\n"), true, orig)
	if string(got) != "new\nline\n" {
		t.Fatalf("got %q", got)
	}
}
