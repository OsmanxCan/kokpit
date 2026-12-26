// Package yanki telefonların internetsiz konuştuğu Yankı protokolünün sunucu tarafı:
// paketleri açar ve üretir. Biçim mobile/PROTOKOL.md'de; aynı örnek paketler
// (mobile/vektorler.json) Kotlin tarafında da denenir.
package yanki

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"unicode/utf8"
)

const (
	version = 1

	KindOpen   = 0
	KindDirect = 1
	KindGroup  = 2

	headerSize = 1 + 1 + 16 + 8 + 1 + 1
	// MaxPacket bir paketin en büyük boyu.
	MaxPacket = 4096
	keySize   = 33
	// IdentitySize açık kimliğin boyu (imza + anlaşma anahtarı).
	IdentitySize = 2 * keySize

	maxName = 60
	// MaxBody bir mesajın en uzun metni (bayt).
	MaxBody = 2000
)

// ErrInvalid paket bozuk, imzası geçersiz veya bu anahtarla açılmıyor.
var ErrInvalid = errors.New("geçersiz Yankı paketi")

// Packet telefondan telefona taşınan paket.
type Packet struct {
	ID        [16]byte
	CreatedAt int64 // ms
	Kind      byte
	Priority  byte
	Hops      byte
	Payload   []byte
}

// Decode paketi ayrıştırır (içeriği açmaz).
func Decode(raw []byte) (*Packet, error) {
	if len(raw) <= headerSize || len(raw) > MaxPacket || raw[0] != version || raw[26] > KindGroup || raw[27] > 2 {
		return nil, ErrInvalid
	}
	p := &Packet{Hops: raw[1], CreatedAt: int64(binary.BigEndian.Uint64(raw[18:])), Kind: raw[26], Priority: raw[27], Payload: raw[headerSize:]}
	copy(p.ID[:], raw[2:18])
	return p, nil
}

// header imza ve şifrelemenin koruduğu alanlar (sekme sayısı hariç hepsi).
func (p *Packet) header() []byte {
	b := make([]byte, 0, headerSize-1)
	b = append(b, version)
	b = append(b, p.ID[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(p.CreatedAt))
	return append(b, p.Kind, p.Priority)
}

// Encode paketi yazar.
func (p *Packet) Encode() []byte {
	h := p.header()
	b := make([]byte, 0, headerSize+len(p.Payload))
	b = append(b, h[0], p.Hops)
	b = append(b, h[1:]...)
	return append(b, p.Payload...)
}

// Hex paketin kimliği.
func (p *Packet) Hex() string { return hex.EncodeToString(p.ID[:]) }

// Public bir telefonun (veya sunucunun) açık kimliği.
type Public [IdentitySize]byte

// ParsePublic açık kimliği doğrular: iki anahtar da eğri üzerinde olmalı.
func ParsePublic(raw []byte) (Public, error) {
	var p Public
	if len(raw) != IdentitySize {
		return p, ErrInvalid
	}
	copy(p[:], raw)
	if _, err := p.signKey(); err != nil {
		return p, err
	}
	if x, _ := elliptic.UnmarshalCompressed(elliptic.P256(), raw[keySize:]); x == nil {
		return p, ErrInvalid
	}
	return p, nil
}

func (p Public) signKey() (*ecdsa.PublicKey, error) {
	x, y := elliptic.UnmarshalCompressed(elliptic.P256(), p[:keySize])
	if x == nil {
		return nil, ErrInvalid
	}
	return &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, nil
}

// ID kişi kimliği: anahtarların özetinin ilk 16 baytı.
func (p Public) ID() string {
	h := sha256.Sum256(p[:])
	return hex.EncodeToString(h[:16])
}

func (p Public) String() string { return hex.EncodeToString(p[:]) }

// Identity özel anahtarlarıyla kimlik.
type Identity struct {
	sign, agree *ecdsa.PrivateKey
	Public      Public
}

// NewIdentity yeni kimlik üretir.
func NewIdentity() (*Identity, error) {
	a, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	b, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return newIdentity(a, b), nil
}

func newIdentity(a, b *ecdsa.PrivateKey) *Identity {
	id := &Identity{sign: a, agree: b}
	copy(id.Public[:], elliptic.MarshalCompressed(elliptic.P256(), a.X, a.Y))
	copy(id.Public[keySize:], elliptic.MarshalCompressed(elliptic.P256(), b.X, b.Y))
	return id
}

// Export özel anahtarları yazar (telefonla aynı biçim: özel 32 | açık 33, iki kez).
func (id *Identity) Export() []byte {
	out := make([]byte, 0, 2*(32+keySize))
	out = append(out, id.sign.D.FillBytes(make([]byte, 32))...)
	out = append(out, id.Public[:keySize]...)
	out = append(out, id.agree.D.FillBytes(make([]byte, 32))...)
	return append(out, id.Public[keySize:]...)
}

// ImportIdentity Export çıktısını okur.
func ImportIdentity(raw []byte) (*Identity, error) {
	const part = 32 + keySize
	if len(raw) != 2*part {
		return nil, ErrInvalid
	}
	key := func(b []byte) (*ecdsa.PrivateKey, error) {
		if _, err := ecdh.P256().NewPrivateKey(b[:32]); err != nil { // aralık denetimi
			return nil, ErrInvalid
		}
		x, y := elliptic.UnmarshalCompressed(elliptic.P256(), b[32:part])
		if x == nil {
			return nil, ErrInvalid
		}
		return &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, D: new(big.Int).SetBytes(b[:32])}, nil
	}
	a, err := key(raw[:part])
	if err != nil {
		return nil, err
	}
	b, err := key(raw[part:])
	if err != nil {
		return nil, err
	}
	return newIdentity(a, b), nil
}

// Opened açılmış paket: gerçekte kimin yazdığı ve ne yazdığı.
type Opened struct {
	Sender  Public
	Content []byte
}

func toSign(p *Packet, context, sender, content []byte) []byte {
	b := append([]byte("yanki1 sign"), p.header()...)
	b = append(b, context...)
	b = append(b, sender...)
	b = append(b, content...)
	h := sha256.Sum256(b)
	return h[:]
}

func verify(p *Packet, context, block []byte) (*Opened, error) {
	if len(block) < IdentitySize+1 {
		return nil, ErrInvalid
	}
	sender, err := ParsePublic(block[:IdentitySize])
	if err != nil {
		return nil, err
	}
	n := int(block[IdentitySize])
	rest := block[IdentitySize+1:]
	if n == 0 || len(rest) <= n {
		return nil, ErrInvalid
	}
	key, err := sender.signKey()
	if err != nil {
		return nil, err
	}
	content := rest[n:]
	if !ecdsa.VerifyASN1(key, toSign(p, context, sender[:], content), rest[:n]) {
		return nil, ErrInvalid
	}
	return &Opened{Sender: sender, Content: content}, nil
}

// OpenOpen açık odanın paketini doğrular.
func OpenOpen(p *Packet) (*Opened, error) {
	if p.Kind != KindOpen {
		return nil, ErrInvalid
	}
	return verify(p, make([]byte, 16), p.Payload)
}

func groupAEAD(p *Packet, key []byte) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, key, p.ID[:], "yanki1 group", 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Group bir grubun kimliği ve anahtarı.
type Group struct {
	ID  [16]byte
	Key [32]byte
}

// NewGroup rastgele kimlik ve anahtar üretir.
func NewGroup() Group {
	var g Group
	rand.Read(g.ID[:])
	rand.Read(g.Key[:])
	return g
}

// OpenGroup grup paketini açar. Paket bu gruba ait değilse ErrInvalid.
func OpenGroup(p *Packet, g Group) (*Opened, error) {
	if p.Kind != KindGroup {
		return nil, ErrInvalid
	}
	aead, err := groupAEAD(p, g.Key[:])
	if err != nil {
		return nil, err
	}
	// Her anahtar tek bir paket için türetilir; sabit nonce bu yüzden güvenli.
	block, err := aead.Open(nil, make([]byte, aead.NonceSize()), p.Payload, p.header())
	if err != nil {
		return nil, ErrInvalid
	}
	return verify(p, g.ID[:], block)
}

// SealGroup içeriği imzalayıp grup için şifreler.
func (id *Identity) SealGroup(g Group, packetID [16]byte, createdAt int64, content []byte) (*Packet, error) {
	p := &Packet{ID: packetID, CreatedAt: createdAt, Kind: KindGroup}
	sig, err := ecdsa.SignASN1(rand.Reader, id.sign, toSign(p, g.ID[:], id.Public[:], content))
	if err != nil {
		return nil, err
	}
	block := append([]byte{}, id.Public[:]...)
	block = append(block, byte(len(sig)))
	block = append(block, sig...)
	block = append(block, content...)
	aead, err := groupAEAD(p, g.Key[:])
	if err != nil {
		return nil, err
	}
	p.Payload = aead.Seal(nil, make([]byte, aead.NonceSize()), block, p.header())
	if headerSize+len(p.Payload) > MaxPacket {
		return nil, ErrInvalid
	}
	return p, nil
}

// Text tür 1: mesaj.
type Text struct{ Name, Body string }

// DecodeText içerik mesajsa okur.
func DecodeText(b []byte) (Text, bool) {
	var t Text
	if len(b) < 2 || b[0] != 1 {
		return t, false
	}
	n := int(b[1])
	if n == 0 || n > maxName || len(b) < 2+n+2 {
		return t, false
	}
	body := b[2+n+2:]
	if len(body) == 0 || len(body) > MaxBody || int(binary.BigEndian.Uint16(b[2+n:])) != len(body) || !utf8.Valid(b[2:2+n]) || !utf8.Valid(body) {
		return t, false
	}
	return Text{string(b[2 : 2+n]), string(body)}, true
}

// EncodeText mesaj içeriği yazar.
func EncodeText(t Text) []byte { return appendText([]byte{1}, t) }

// EncodeRelayed tür 5: sunucunun, internetten yazan bir kullanıcının mesajını iletmesi.
// Telefon bunu sadece grubun sunucusu imzaladıysa kabul eder.
func EncodeRelayed(userID string, t Text) []byte {
	b := append([]byte{5, byte(len(userID))}, userID...)
	return appendText(b, t)
}

func appendText(b []byte, t Text) []byte {
	name, body := cut(cleanName(t.Name), maxName), cut(t.Body, MaxBody)
	b = append(b, byte(len(name)))
	b = append(b, name...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(body)))
	return append(b, body...)
}

// cleanName denetim ve yön değiştirme karakterlerini atar (telefon bunları reddeder).
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r < 0xa0 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s)
	if s = strings.TrimSpace(s); s == "" {
		return "?"
	}
	return s
}

// cut metni harf ortasından bölmeden kısaltır.
func cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const mark = "…"
	n := max - len(mark)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + mark
}
