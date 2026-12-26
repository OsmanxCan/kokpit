package sitewizard

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// HTTPS seçenekleri (tünelsiz siteler için).
const (
	HTTPSNone    = "none"
	HTTPSCertbot = "certbot"
	HTTPSOrigin  = "origin"
)

// CertbotInstall certbot kurulu değilse gösterilen komut. Kokpit kendisi paket kurmaz.
const CertbotInstall = "sudo apt install certbot python3-certbot-nginx"

var emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}$`)

func validEmail(s string) bool { return len(s) <= 254 && emailRe.MatchString(s) }

const maxPEM = 64 << 10

// validateOrigin yapıştırılan Cloudflare Origin sertifikasını ve anahtarını doğrular. Hata
// mesajlarında sertifika veya anahtar içeriği yer almaz.
func validateOrigin(host, certPEM, keyPEM string, now time.Time) error {
	certPEM, keyPEM = strings.TrimSpace(certPEM), strings.TrimSpace(keyPEM)
	if certPEM == "" || keyPEM == "" {
		return errors.New("Origin sertifikası için sertifikayı ve özel anahtarı yapıştır")
	}
	if len(certPEM) > maxPEM || len(keyPEM) > maxPEM {
		return errors.New("sertifika veya anahtar çok büyük")
	}
	var leaf *x509.Certificate
	rest := []byte(certPEM)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return errors.New("sertifika okunamadı; PEM biçiminde olmalı (-----BEGIN CERTIFICATE----- ile başlar)")
			}
			leaf = c
			break
		}
	}
	if leaf == nil {
		return errors.New("sertifika bulunamadı; PEM biçiminde olmalı (-----BEGIN CERTIFICATE----- ile başlar)")
	}
	kb, _ := pem.Decode([]byte(keyPEM))
	if kb == nil || !strings.Contains(kb.Type, "PRIVATE KEY") {
		return errors.New("özel anahtar okunamadı; PEM biçiminde olmalı (-----BEGIN PRIVATE KEY----- ile başlar)")
	}
	if _, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM)); err != nil {
		return errors.New("sertifika ile özel anahtar birbirine ait değil")
	}
	if err := leaf.VerifyHostname(host); err != nil {
		names := leaf.DNSNames
		if len(names) == 0 {
			names = []string{leaf.Subject.CommonName}
		}
		return fmt.Errorf("sertifika %s adını kapsamıyor (kapsadığı adlar: %s)", host, strings.Join(names, ", "))
	}
	if now.After(leaf.NotAfter) {
		return fmt.Errorf("sertifikanın süresi %s tarihinde dolmuş", leaf.NotAfter.Format("2006-01-02"))
	}
	if now.Before(leaf.NotBefore) {
		return fmt.Errorf("sertifika henüz geçerli değil (%s tarihinden itibaren)", leaf.NotBefore.Format("2006-01-02"))
	}
	return nil
}

// certPaths sitenin Origin sertifikası ve anahtarının yolları.
func (w *Wizard) certPaths(host string) (cert, key string) {
	return filepath.Join(w.CertDir, host+".pem"), filepath.Join(w.CertDir, host+".key")
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil { // umask'tan bağımsız
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// writeCert sertifikayı (0644) ve anahtarı (0600) Kokpit'in sertifika klasörüne (0700) yazar.
func (w *Wizard) writeCert(host, certPEM, keyPEM string) error {
	if err := os.MkdirAll(w.CertDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(w.CertDir, 0o700); err != nil {
		return err
	}
	cert, key := w.certPaths(host)
	if err := writeAtomic(key, []byte(strings.TrimSpace(keyPEM)+"\n"), 0o600); err != nil {
		return err
	}
	if err := writeAtomic(cert, []byte(strings.TrimSpace(certPEM)+"\n"), 0o644); err != nil {
		os.Remove(key)
		return err
	}
	return nil
}

// removeCertFile sadece Kokpit'in sertifika klasöründeki dosyaları siler.
func (w *Wizard) removeCertFile(p string) error {
	if p == "" || filepath.Dir(filepath.Clean(p)) != filepath.Clean(w.CertDir) {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (w *Wizard) certbotInstalled() bool {
	_, err := exec.LookPath(w.CertbotBin)
	return err == nil
}

var certbotTimeout = 5 * time.Minute

func (w *Wizard) runCertbot(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), certbotTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, w.CertbotBin, args...).CombinedOutput()
	if ctx.Err() != nil {
		return string(out), errors.New("certbot zaman aşımına uğradı")
	}
	return string(out), err
}

// certbotArgs sertifika almak için certbot argümanları (girdiler önceden doğrulanmış olmalı).
func certbotArgs(host, email string) []string {
	a := []string{"--nginx", "-d", host, "--non-interactive", "--agree-tos"}
	if email != "" {
		a = append(a, "--email", email)
	} else {
		a = append(a, "--register-unsafely-without-email")
	}
	return append(a, "--redirect")
}

// meaningfulLines certbot çıktısının son anlamlı satırları (log dosyası ve yardım satırları hariç).
func meaningfulLines(out string, n int) string {
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		if l == "" || strings.HasPrefix(l, "- - -") || strings.HasPrefix(low, "saving debug log") ||
			strings.HasPrefix(low, "ask for help") || strings.HasPrefix(low, "see the logfile") ||
			strings.Contains(low, "community.letsencrypt.org") || strings.HasPrefix(low, "to fix these errors") {
			continue
		}
		keep = append(keep, l)
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	if len(keep) == 0 {
		return "certbot çıktı vermeden başarısız oldu"
	}
	return strings.Join(keep, " / ")
}
