package portscan

// Engellenen paketleri kernel loguna (ve oradan syslog, kern.log ve journal'a) yazdırmak
// yerine NFLOG ile doğrudan Kokpit'e iletir. Böylece internetten gelen sürekli tarama
// trafiği diskte yer kaplamaz. Netlink (nfnetlink_log) protokolü standart kütüphaneyle
// konuşulur; NFLOG kullanılamazsa düşük sınırlı LOG kuralına geri dönülür.

import (
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"time"
)

const (
	nflogGroup = 6464

	netlinkNetfilter = 12 // NETLINK_NETFILTER
	nfnlSubsysULOG   = 4

	nfulnlMsgPacket = 0
	nfulnlMsgConfig = 1

	nfulaCfgCmd  = 1
	nfulaCfgMode = 2

	nfulnlCfgCmdBind     = 1
	nfulnlCfgCmdPFBind   = 3
	nfulnlCfgCmdPFUnbind = 4
	nfulnlCopyPacket     = 2

	nfulaTimestamp = 3
	nfulaPayload   = 9

	nlmsgError = 2
	nlmsgDone  = 3

	copyRange = 96 // IP + TCP başlığı için yeterli
)

func nlAttr(typ uint16, data []byte) []byte {
	l := 4 + len(data)
	b := make([]byte, (l+3)&^3)
	binary.LittleEndian.PutUint16(b[0:], uint16(l))
	binary.LittleEndian.PutUint16(b[2:], typ)
	copy(b[4:], data)
	return b
}

// nfConfigMsg nfulnl yapılandırma mesajı üretir. Netlink başlığı makine sıralı
// (amd64/arm64'te little-endian), nfgenmsg'deki grup numarası ağ sıralıdır.
func nfConfigMsg(seq uint32, family uint8, group uint16, attrs ...[]byte) []byte {
	body := []byte{family, 0, byte(group >> 8), byte(group)}
	for _, a := range attrs {
		body = append(body, a...)
	}
	b := make([]byte, 16, 16+len(body))
	binary.LittleEndian.PutUint32(b[0:], uint32(16+len(body)))
	binary.LittleEndian.PutUint16(b[4:], nfnlSubsysULOG<<8|nfulnlMsgConfig)
	binary.LittleEndian.PutUint16(b[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_ACK)
	binary.LittleEndian.PutUint32(b[8:], seq)
	return append(b, body...)
}

// nflogConn bir NFLOG grubuna bağlı netlink soketi.
type nflogConn struct{ fd int }

func openNflog(group uint16) (*nflogConn, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, netlinkNetfilter)
	if err != nil {
		return nil, err
	}
	c := &nflogConn{fd: fd}
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		c.Close()
		return nil, err
	}
	syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1<<20)
	tv := syscall.Timeval{Sec: 2}
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)

	mode := make([]byte, 6)
	binary.BigEndian.PutUint32(mode, copyRange)
	mode[4] = nfulnlCopyPacket
	// Eski kernel'lerde aile bağlaması gerekiyordu; yenilerinde etkisiz, hatası önemsiz.
	steps := []struct {
		msg      []byte
		required bool
	}{
		{nfConfigMsg(1, syscall.AF_INET, 0, nlAttr(nfulaCfgCmd, []byte{nfulnlCfgCmdPFUnbind})), false},
		{nfConfigMsg(2, syscall.AF_INET, 0, nlAttr(nfulaCfgCmd, []byte{nfulnlCfgCmdPFBind})), false},
		{nfConfigMsg(3, syscall.AF_INET6, 0, nlAttr(nfulaCfgCmd, []byte{nfulnlCfgCmdPFUnbind})), false},
		{nfConfigMsg(4, syscall.AF_INET6, 0, nlAttr(nfulaCfgCmd, []byte{nfulnlCfgCmdPFBind})), false},
		{nfConfigMsg(5, syscall.AF_UNSPEC, group, nlAttr(nfulaCfgCmd, []byte{nfulnlCfgCmdBind})), true},
		{nfConfigMsg(6, syscall.AF_UNSPEC, group, nlAttr(nfulaCfgMode, mode)), true},
	}
	for _, s := range steps {
		if err := c.request(s.msg); err != nil && s.required {
			c.Close()
			return nil, err
		}
	}
	tv = syscall.Timeval{}
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	return c, nil
}

// request mesajı gönderir ve onayını (NLMSG_ERROR) bekler.
func (c *nflogConn) request(msg []byte) error {
	if err := syscall.Sendto(c.fd, msg, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}
	seq := binary.LittleEndian.Uint32(msg[8:])
	buf := make([]byte, 8192)
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			return err
		}
		for b := buf[:n]; len(b) >= 16; {
			l := int(binary.LittleEndian.Uint32(b))
			if l < 16 || l > len(b) {
				break
			}
			typ := binary.LittleEndian.Uint16(b[4:])
			if typ == nlmsgError && binary.LittleEndian.Uint32(b[8:]) == seq && l >= 20 {
				if code := int32(binary.LittleEndian.Uint32(b[16:])); code != 0 {
					return syscall.Errno(-code)
				}
				return nil
			}
			next := (l + 3) &^ 3
			if next >= len(b) {
				break
			}
			b = b[next:]
		}
	}
}

func (c *nflogConn) Close() { syscall.Close(c.fd) }

// read paketleri okuyup fn'e verir; soket hatasında döner. Alıcı tampon taşarsa
// (ENOBUFS) bazı paketler kaybolur, okumaya devam edilir.
func (c *nflogConn) read(fn func(Packet)) error {
	buf := make([]byte, 1<<16)
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			if errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.EINTR) {
				continue
			}
			return err
		}
		for _, p := range parseNflog(buf[:n], time.Now()) {
			fn(p)
		}
	}
}

// parseNflog bir netlink okumasındaki NFLOG paket mesajlarını çözer.
func parseNflog(b []byte, now time.Time) []Packet {
	var out []Packet
	for len(b) >= 16 {
		l := int(binary.LittleEndian.Uint32(b))
		if l < 16 || l > len(b) {
			break
		}
		msg := b[:l]
		if next := (l + 3) &^ 3; next < len(b) {
			b = b[next:]
		} else {
			b = nil
		}
		typ := binary.LittleEndian.Uint16(msg[4:])
		if typ == nlmsgDone || typ != nfnlSubsysULOG<<8|nfulnlMsgPacket || len(msg) < 20 {
			continue
		}
		family := msg[16]
		ts := now
		var payload []byte
		for a := msg[20:]; len(a) >= 4; {
			al := int(binary.LittleEndian.Uint16(a))
			at := binary.LittleEndian.Uint16(a[2:]) & 0x3fff
			if al < 4 || al > len(a) {
				break
			}
			data := a[4:al]
			switch at {
			case nfulaPayload:
				payload = data
			case nfulaTimestamp:
				if len(data) >= 16 {
					sec, usec := binary.BigEndian.Uint64(data), binary.BigEndian.Uint64(data[8:])
					if sec > 0 {
						ts = time.Unix(int64(sec), int64(usec)*1000)
					}
				}
			}
			if next := (al + 3) &^ 3; next < len(a) {
				a = a[next:]
			} else {
				a = nil
			}
		}
		if p, ok := parseIPPacket(family, payload); ok {
			p.TS = ts
			out = append(out, p)
		}
	}
	return out
}

// parseIPPacket IP paketinin kaynağını, hedef portunu ve tarama türünü çıkarır.
// Sınıflandırma ParseLine ile aynıdır.
func parseIPPacket(family byte, b []byte) (Packet, bool) {
	var p Packet
	var proto byte
	var l4 []byte
	switch {
	case family == syscall.AF_INET && len(b) >= 20 && b[0]>>4 == 4:
		ihl := int(b[0]&0x0f) * 4
		if ihl < 20 || len(b) < ihl {
			return p, false
		}
		if binary.BigEndian.Uint16(b[6:])&0x1fff != 0 { // parça; port bilgisi yok
			return p, false
		}
		proto, l4 = b[9], b[ihl:]
		p.Src = net.IP(b[12:16]).String()
	case family == syscall.AF_INET6 && len(b) >= 40 && b[0]>>4 == 6:
		proto, l4 = b[6], b[40:]
		p.Src = net.IP(b[8:24]).String()
	default:
		return p, false
	}
	switch proto {
	case syscall.IPPROTO_UDP:
		if len(l4) < 4 {
			return p, false
		}
		p.Proto, p.Kind = "UDP", "UDP"
		p.Port = int(binary.BigEndian.Uint16(l4[2:]))
	case syscall.IPPROTO_TCP:
		if len(l4) < 14 {
			return p, false
		}
		p.Proto = "TCP"
		p.Port = int(binary.BigEndian.Uint16(l4[2:]))
		f := l4[13]
		const fin, syn, rst, psh, ack, urg = 0x01, 0x02, 0x04, 0x08, 0x10, 0x20
		switch {
		case f&(ack|rst) != 0:
			return p, false
		case f&syn != 0:
			p.Kind = "SYN"
		case f&(fin|psh|urg) == fin|psh|urg:
			p.Kind = "XMAS"
		case f&fin != 0:
			p.Kind = "FIN"
		case f&0x3f == 0:
			p.Kind = "NULL"
		default:
			p.Kind = "OTHER"
		}
	default:
		return p, false
	}
	if p.Port <= 0 {
		return p, false
	}
	return p, true
}
