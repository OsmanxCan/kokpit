package crypt

// Gizli değerlerin (örn. deploy erişim token'ları) diskte şifreli saklanması.
// AES-256-GCM kullanılır; anahtar veri klasöründeki secret.key dosyasında (0600)
// tutulur ve ilk kullanımda rastgele üretilir. Böylece ayar/yedek dosyası tek
// başına sızsa bile token'lar okunamaz.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	secretKeyFile = "secret.key"
	sealPrefix    = "v1:"
)

// Box gizli değerleri şifreler ve çözer.
type Box struct {
	aead cipher.AEAD
}

// OpenBox veri klasöründeki anahtarı okur; yoksa oluşturur.
func OpenBox(dataDir string) (*Box, error) {
	p := filepath.Join(dataDir, secretKeyFile)
	key, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) { // aynı anda başka biri oluşturdu
				return OpenBox(dataDir)
			}
			return nil, err
		}
		if _, err := f.Write(key); err != nil {
			f.Close()
			os.Remove(p)
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s bozuk (32 bayt olmalı)", p)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal düz metni şifreler; "v1:<base64>" döner.
func (b *Box) Seal(plain string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return sealPrefix + base64.RawStdEncoding.EncodeToString(ct), nil
}

// IsSealed değerin Seal ile şifrelenmiş biçimde olup olmadığını söyler.
func IsSealed(v string) bool { return strings.HasPrefix(v, sealPrefix) }

// Open Seal ile şifrelenmiş değeri çözer.
func (b *Box) Open(sealed string) (string, error) {
	if !strings.HasPrefix(sealed, sealPrefix) {
		return "", errors.New("şifreli değer tanınmadı")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, sealPrefix))
	if err != nil {
		return "", errors.New("şifreli değer bozuk")
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("şifreli değer bozuk")
	}
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("şifreli değer çözülemedi (anahtar değişmiş olabilir)")
	}
	return string(pt), nil
}
