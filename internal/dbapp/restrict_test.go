package dbapp

import (
	"io"
	"strings"
	"testing"
)

func TestRestrictFilter(t *testing.T) {
	long := strings.Repeat("x", 200<<10)
	in := "\\restrict AbC123\nSELECT 1;\n  \\restrict notatlinestart\n" + long + "\\unrestrict Q\n\\unrestrict AbC123\r\nCOPY t FROM stdin;\n\\.\n\\unrestrict AbC123"
	want := "SELECT 1;\n  \\restrict notatlinestart\n" + long + "\\unrestrict Q\nCOPY t FROM stdin;\n\\.\n"
	got, err := io.ReadAll(newRestrictFilter(strings.NewReader(in)))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("filter output mismatch (%d vs %d bytes)", len(got), len(want))
	}
	if k := restrictKey(); len(k) < 40 || strings.Trim(k, "0123456789abcdefk") != "" {
		t.Fatalf("key %q", k)
	}
}
