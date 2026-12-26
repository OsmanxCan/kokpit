package userref

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// IDPrefix kullanıcı kimliklerinin öneki. Yeni kullanıcı adları bu önekle başlayamaz
// (ReservedUsername), böylece bir kullanıcı adı bir kimlikle karıştırılamaz.
const IDPrefix = "u_"

// idHexLen kimlikteki onaltılık karakter sayısı (80 bit rastgelelik).
const idHexLen = 20

// IDLen kimliğin uzunluğu ("u_" + 20 onaltılık karakter = 22).
const IDLen = len(IDPrefix) + idHexLen

// NewID yeni, rastgele kullanıcı kimliği (crypto/rand).
func NewID() string {
	b := make([]byte, idHexLen/2)
	if _, err := rand.Read(b); err != nil {
		panic("userref: rastgele kimlik üretilemedi: " + err.Error())
	}
	return IDPrefix + hex.EncodeToString(b)
}

// LegacyID kimliği olmayan (0.9 ve öncesinden kalan) kullanıcıya verilen kimlik.
// Kullanıcı adı ve oluşturulma zamanından türetilir: panel ve aynı anda çalışan
// "kokpit kullanici-ekle" komutu aynı eski kullanıcıya aynı kimliği verir.
// Yeni kullanıcılar her zaman NewID ile rastgele kimlik alır.
func LegacyID(username string, createdAt int64) string {
	return IDPrefix + hashHex("kokpit-legacy-user\x00"+username+"\x00"+strconv.FormatInt(createdAt, 10), idHexLen)
}

// IsIDFormat değer tam olarak kimlik biçiminde mi ("u_" + 20 küçük onaltılık karakter)?
func IsIDFormat(v string) bool {
	if len(v) != IDLen || !strings.HasPrefix(v, IDPrefix) {
		return false
	}
	for _, c := range v[len(IDPrefix):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ReservedUsername yeni kullanıcı adı olarak kullanılamaz mı? Kimlik önekiyle ("u_",
// büyük/küçük harf fark etmez) başlayan adlar ayrılmıştır. Daha önce böyle adla açılmış
// hesaplar çalışmaya devam eder; sadece yenileri engellenir.
func ReservedUsername(name string) bool {
	return len(name) >= len(IDPrefix) && strings.EqualFold(name[:len(IDPrefix)], IDPrefix)
}

func hashHex(s string, n int) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:n]
}
