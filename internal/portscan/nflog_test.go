package portscan

import (
	"encoding/binary"
	"net"
	"syscall"
	"testing"
	"time"
)

func ipv4(src string, proto byte, l4 []byte) []byte {
	b := make([]byte, 20)
	b[0] = 0x45
	b[9] = proto
	copy(b[12:], net.ParseIP(src).To4())
	return append(b, l4...)
}

func tcp(port uint16, flags byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b[0:], 40000)
	binary.BigEndian.PutUint16(b[2:], port)
	b[13] = flags
	return b
}

func nflogMsg(family byte, payload []byte, ts int64) []byte {
	body := []byte{family, 0, 0x19, 0x40}
	if ts > 0 {
		t := make([]byte, 16)
		binary.BigEndian.PutUint64(t, uint64(ts))
		body = append(body, nlAttr(nfulaTimestamp, t)...)
	}
	body = append(body, nlAttr(4, []byte{1, 0, 0, 0})...) // ilgisiz öznitelik
	body = append(body, nlAttr(nfulaPayload, payload)...)
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b, uint32(16+len(body)))
	binary.LittleEndian.PutUint16(b[4:], nfnlSubsysULOG<<8|nfulnlMsgPacket)
	return append(b, body...)
}

func TestParseIPPacket(t *testing.T) {
	cases := []struct {
		flags byte
		kind  string
		ok    bool
	}{{0x02, "SYN", true}, {0x12, "", false}, {0x04, "", false}, {0x29, "XMAS", true}, {0x01, "FIN", true}, {0x00, "NULL", true}}
	for _, c := range cases {
		p, ok := parseIPPacket(syscall.AF_INET, ipv4("149.104.77.172", syscall.IPPROTO_TCP, tcp(3128, c.flags)))
		if ok != c.ok || (ok && (p.Kind != c.kind || p.Port != 3128 || p.Src != "149.104.77.172" || p.Proto != "TCP")) {
			t.Errorf("flags %#x: %+v %v", c.flags, p, ok)
		}
	}
	udp := []byte{0, 1, 0, 53, 0, 8, 0, 0}
	if p, ok := parseIPPacket(syscall.AF_INET, ipv4("1.2.3.4", syscall.IPPROTO_UDP, udp)); !ok || p.Kind != "UDP" || p.Port != 53 {
		t.Errorf("udp: %+v %v", p, ok)
	}
	v6 := make([]byte, 40)
	v6[0], v6[6] = 0x60, syscall.IPPROTO_TCP
	copy(v6[8:], net.ParseIP("2001:db8::7"))
	if p, ok := parseIPPacket(syscall.AF_INET6, append(v6, tcp(22, 0x02)...)); !ok || p.Src != "2001:db8::7" || p.Port != 22 {
		t.Errorf("v6: %+v %v", p, ok)
	}
	frag := ipv4("1.2.3.4", syscall.IPPROTO_TCP, tcp(80, 0x02))
	binary.BigEndian.PutUint16(frag[6:], 5)
	if _, ok := parseIPPacket(syscall.AF_INET, frag); ok {
		t.Error("parça kabul edildi")
	}
	if _, ok := parseIPPacket(syscall.AF_INET, []byte{0x45, 0}); ok {
		t.Error("kısa paket kabul edildi")
	}
}

func TestParseNflog(t *testing.T) {
	now := time.Unix(2000, 0)
	buf := append(nflogMsg(syscall.AF_INET, ipv4("5.6.7.8", syscall.IPPROTO_TCP, tcp(3128, 0x02)), 1798270000),
		nflogMsg(syscall.AF_INET, ipv4("5.6.7.9", syscall.IPPROTO_TCP, tcp(23, 0x02)), 0)...)
	buf = append(buf, 1, 2, 3) // bozuk kuyruk
	ps := parseNflog(buf, now)
	if len(ps) != 2 || ps[0].Src != "5.6.7.8" || ps[0].TS.Unix() != 1798270000 || ps[1].Port != 23 || !ps[1].TS.Equal(now) {
		t.Fatalf("%+v", ps)
	}
}

func TestRuleArgs(t *testing.T) {
	// eski 1.2.0 kuralı silinecekler listesinde, yeni kurallar onunla aynı değil
	old := legacyRuleArgs[0]
	if old[len(old)-5] != "LOG" || old[len(old)-7] != "3000" {
		t.Fatalf("%v", old)
	}
	for _, r := range [][]string{nflogRuleArgs, logRuleArgs} {
		if len(r) == len(old) && r[len(r)-7] == "3000" && r[len(r)-5] == "LOG" {
			t.Fatalf("yeni kural eskiyle aynı: %v", r)
		}
	}
}
