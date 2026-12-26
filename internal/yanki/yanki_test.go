package yanki

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Bağımsız bir sürümle üretilmiş paketler; Kotlin testleri de aynılarını açar.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("../../mobile/vektorler.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ A, B, Open, Group, GroupID, GroupKey, Name, Body string }
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	a, err := ImportIdentity(unhex(t, v.A))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Export(), unhex(t, v.A)) {
		t.Fatal("export")
	}
	var g Group
	copy(g.ID[:], unhex(t, v.GroupID))
	copy(g.Key[:], unhex(t, v.GroupKey))
	for _, c := range []struct {
		raw  string
		open func(*Packet) (*Opened, error)
	}{{v.Open, OpenOpen}, {v.Group, func(p *Packet) (*Opened, error) { return OpenGroup(p, g) }}} {
		b := unhex(t, c.raw)
		p, err := Decode(b)
		if err != nil || !bytes.Equal(p.Encode(), b) {
			t.Fatal("decode", err)
		}
		o, err := c.open(p)
		if err != nil || o.Sender != a.Public {
			t.Fatal("open", err)
		}
		if x, ok := DecodeText(o.Content); !ok || x.Name != v.Name || x.Body != v.Body {
			t.Fatalf("%+v", x)
		}
		// sekme dışında değişen her bayt fark edilir
		for i := range b {
			bad := append([]byte{}, b...)
			bad[i] ^= 1
			p, err := Decode(bad)
			if err == nil {
				_, err = c.open(p)
			}
			if (err == nil) != (i == 1) {
				t.Fatalf("bayt %d: %v", i, err)
			}
		}
	}
}

func TestSealGroup(t *testing.T) {
	id, _ := NewIdentity()
	g, other := NewGroup(), NewGroup()
	p, err := id.SealGroup(g, [16]byte{1}, 5, EncodeRelayed("u_0123456789abcdef0123", Text{"Ayşe\n", strings.Repeat("ş", 1500)}))
	if err != nil {
		t.Fatal(err)
	}
	q, err := Decode(p.Encode())
	if err != nil {
		t.Fatal(err)
	}
	o, err := OpenGroup(q, g)
	if err != nil || o.Sender != id.Public {
		t.Fatal(err)
	}
	if o.Content[0] != 5 || !utf8.Valid(o.Content[24+6+2:]) || len(o.Content) > 24+6+2+MaxBody || !bytes.HasSuffix(o.Content, []byte("…")) {
		t.Fatalf("%q", o.Content[:40])
	}
	if _, err := OpenGroup(q, other); err == nil {
		t.Fatal("başka grubun anahtarıyla açıldı")
	}
	same := g
	same.ID = other.ID
	if _, err := OpenGroup(q, same); err == nil {
		t.Fatal("başka gruba taşınabildi")
	}
}

func TestGarbage(t *testing.T) {
	for n := 0; n < 200; n++ {
		if p, err := Decode(bytes.Repeat([]byte{1}, n)); err == nil {
			OpenOpen(p)
			OpenGroup(p, Group{})
		}
		DecodeText(bytes.Repeat([]byte{1}, n))
		ParsePublic(bytes.Repeat([]byte{2}, n))
		ImportIdentity(make([]byte, n))
	}
	if _, ok := DecodeText(EncodeText(Text{"a", ""})); ok {
		t.Fatal("boş metin")
	}
}
