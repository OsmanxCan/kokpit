package dbapp

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
)

const (
	// MaxImportBytes yüklenen dosyanın en büyük boyutu.
	MaxImportBytes = 100 << 20
	// maxImportUncompressed .gz açıldıktan sonraki sınır (sıkıştırma bombasına karşı).
	maxImportUncompressed = 1 << 30
	ImportTimeout         = 10 * time.Minute
	DumpTimeout           = 60 * time.Minute
	outputTail            = 4 << 10
)

// Tools istemci araçlarının kurulu olup olmadığı.
func Tools() map[string]bool {
	out := map[string]bool{}
	for _, t := range []string{"mysqldump", "mysql", "pg_dump", "psql"} {
		_, err := exec.LookPath(t)
		out[t] = err == nil
	}
	return out
}

func toolMissing(tool string, pg bool) error {
	hint := "sudo apt install mariadb-client"
	if pg {
		hint = "sudo apt install postgresql-client"
	}
	return &Error{Code: 501, Msg: tool + " kurulu değil", Hint: hint}
}

var (
	mariaOnce   sync.Once
	mariaClient bool
)

// isMariaClient kurulu mysql istemcisi MariaDB'nin mi (seçenek adları farklı)?
func isMariaClient() bool {
	mariaOnce.Do(func() {
		out, _ := exec.Command("mysql", "--version").CombinedOutput()
		mariaClient = bytes.Contains(bytes.ToLower(out), []byte("mariadb"))
	})
	return mariaClient
}

// optQuote MySQL seçenek dosyası için değeri tırnaklar.
func optQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

// mysqlOptionFile şifreyi argv yerine geçici 0600 seçenek dosyasına yazar.
func mysqlOptionFile(dir string, p dbconn.Params) (string, error) {
	tmp := filepath.Join(dir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(tmp, "my-*.cnf") // 0600
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("[client]\n")
	b.WriteString("user=" + optQuote(p.User) + "\n")
	b.WriteString("password=" + optQuote(p.Password) + "\n")
	b.WriteString("host=" + optQuote(p.Host) + "\n")
	b.WriteString("port=" + strconv.Itoa(p.Port) + "\n")
	b.WriteString("protocol=tcp\n")
	if isMariaClient() {
		switch p.TLS {
		case dbconn.TLSOff:
			b.WriteString("skip-ssl\n")
		case dbconn.TLSRequire:
			b.WriteString("ssl\n")
		case dbconn.TLSVerify:
			b.WriteString("ssl\nssl-verify-server-cert\n")
		}
	} else {
		mode := map[string]string{dbconn.TLSOff: "DISABLED", dbconn.TLSPrefer: "PREFERRED", dbconn.TLSRequire: "REQUIRED", dbconn.TLSVerify: "VERIFY_IDENTITY"}[p.TLS]
		if mode != "" {
			b.WriteString("ssl-mode=" + mode + "\n")
		}
	}
	b.WriteString("[mysql]\nconnect-timeout=8\n") // mysqldump bu seçeneği tanımıyor
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// toolEnv araçlar için temiz ortam (kullanıcının PG*/MYSQL* değişkenleri karışmasın).
func toolEnv(dir string, p dbconn.Params, db string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "HOME=" + filepath.Join(dir, "tmp")}
	if p.Engine == dbconn.Postgres {
		env = append(env,
			"PGHOST="+p.Host, "PGPORT="+strconv.Itoa(p.Port), "PGUSER="+p.User, "PGPASSWORD="+p.Password,
			"PGDATABASE="+db, "PGSSLMODE="+dbconn.PGSSLMode(p.TLS), "PGCONNECT_TIMEOUT=8",
			"PGAPPNAME=kokpit", "PGPASSFILE=/dev/null", "PGSERVICEFILE=/dev/null")
		if p.TLS == dbconn.TLSVerify {
			env = append(env, "PGSSLROOTCERT=system")
		}
	}
	return env
}

// tailBuffer son n baytı tutar.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	n   int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.n {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.n:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.buf), "?")
}

// Dump mysqldump/pg_dump çıktısını akıtır.
func (a *App) Dump(ctx context.Context, id, db, schema, table string, start func(filename string) io.Writer) (started bool, err error) {
	c, err := a.St.Get(id)
	if err != nil {
		return false, err
	}
	pg := c.Engine == dbconn.Postgres
	tool := "mysqldump"
	if pg {
		tool = "pg_dump"
	}
	bin, err := exec.LookPath(tool)
	if err != nil {
		return false, toolMissing(tool, pg)
	}
	vctx, vcancel := context.WithTimeout(ctx, QueryTimeout)
	t, err := a.open(vctx, id, db)
	if err != nil {
		vcancel()
		return false, err
	}
	if t.name == "" {
		vcancel()
		return false, userErr(400, "veritabanı seçilmedi")
	}
	var ti TableInfo
	if table != "" {
		if ti, err = t.lookupTable(vctx, schema, table); err != nil {
			vcancel()
			return false, err
		}
	}
	vcancel()

	ctx, cancel := context.WithTimeout(ctx, DumpTimeout)
	defer cancel()
	var args []string
	if pg {
		args = []string{"--no-password", "--format=plain", "--encoding=UTF8", "--clean", "--if-exists"}
		if table != "" {
			// -t bir desen alır; çift tırnak içindeki adlar birebir eşleşir
			args = append(args, "--table="+QuoteIdent(ti.Schema, true)+"."+QuoteIdent(ti.Name, true))
		}
	} else {
		optFile, err := mysqlOptionFile(a.St.Dir(), t.p)
		if err != nil {
			return false, err
		}
		defer os.Remove(optFile)
		args = []string{"--defaults-file=" + optFile, "--single-transaction", "--quick", "--routines", "--triggers",
			"--no-tablespaces", "--hex-blob", "--default-character-set=utf8mb4"}
		if !isMariaClient() {
			args = append(args, "--column-statistics=0", "--set-gtid-purged=OFF")
		}
		args = append(args, "--", t.name)
		if table != "" {
			args = append(args, ti.Name)
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = toolEnv(a.St.Dir(), t.p, t.name)
	cmd.Dir = filepath.Join(a.St.Dir(), "tmp")
	os.MkdirAll(cmd.Dir, 0o700)
	stderr := &tailBuffer{n: outputTail}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	// ilk parçayı bekle: kimlik doğrulama gibi erken hatalar düzgün JSON hata olarak dönsün
	first := make([]byte, 32<<10)
	n, rerr := io.ReadAtLeast(out, first, 1)
	if n == 0 {
		werr := cmd.Wait()
		if werr == nil && (rerr == nil || errors.Is(rerr, io.EOF)) {
			werr = errors.New("araç çıktı üretmedi")
		}
		return false, &Error{Code: 400, Msg: tool + " başarısız: " + strings.TrimSpace(stderr.String()) + " (" + werr.Error() + ")"}
	}
	name := t.name
	if table != "" {
		name += "-" + ti.Name
	}
	w := start(SafeFilename(name) + "-" + time.Now().Format("20060102-150405") + ".sql")
	if _, err := w.Write(first[:n]); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return true, err
	}
	_, cerr := io.Copy(w, out)
	werr := cmd.Wait()
	if cerr != nil {
		return true, cerr
	}
	if werr != nil {
		return true, fmt.Errorf("%s başarısız: %s (%v)", tool, strings.TrimSpace(stderr.String()), werr)
	}
	return true, nil
}

// ImportResult içe aktarma sonucu.
type ImportResult struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

type limitedReader struct {
	r        io.Reader
	n        int64
	exceeded bool
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		l.exceeded = true
		return 0, errors.New("açılmış dosya 1 GB sınırını aşıyor")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// Import .sql (veya .sql.gz) dosyasını mysql/psql istemcisine stdin ile verir.
func (a *App) Import(ctx context.Context, id, db string, src io.Reader, gz bool) (*ImportResult, error) {
	c, err := a.St.Get(id)
	if err != nil {
		return nil, err
	}
	if c.ReadOnly {
		return nil, ErrReadOnly
	}
	pg := c.Engine == dbconn.Postgres
	tool := "mysql"
	if pg {
		tool = "psql"
	}
	bin, err := exec.LookPath(tool)
	if err != nil {
		return nil, toolMissing(tool, pg)
	}
	vctx, vcancel := context.WithTimeout(ctx, QueryTimeout)
	t, err := a.open(vctx, id, db)
	vcancel()
	if err != nil {
		return nil, err
	}
	if t.p.ReadOnly {
		return nil, ErrReadOnly
	}
	var in io.Reader = src
	if gz {
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, userErr(400, "gzip dosyası açılamadı: "+err.Error())
		}
		defer zr.Close()
		in = zr
	}
	lr := &limitedReader{r: in, n: maxImportUncompressed}

	ctx, cancel := context.WithTimeout(ctx, ImportTimeout)
	defer cancel()
	var args []string
	// İstemci panelin bilgisayarında (root) çalışır: dosyadaki istemci komutları
	// (\! kabuk, system, source, \i, \o |…, LOAD DATA LOCAL) çalıştırılmamalı.
	var stdin io.Reader = lr
	if pg {
		args = []string{"-X", "--no-password", "-v", "ON_ERROR_STOP=1", "-q"}
		// \restrict: rastgele anahtarla \unrestrict gelene kadar bütün ters bölü
		// komutları reddedilir (psql 13.22, 14.19, 15.14, 16.10, 17.6 ve sonrası; eski
		// psql "invalid command" ile durur). Dökümdeki kendi \restrict satırları atılır.
		stdin = io.MultiReader(strings.NewReader("\\restrict "+restrictKey()+"\n"), newRestrictFilter(lr))
	} else {
		optFile, err := mysqlOptionFile(a.St.Dir(), t.p)
		if err != nil {
			return nil, err
		}
		defer os.Remove(optFile)
		// --binary-mode: etkileşimsiz modda charset ve delimiter dışındaki istemci
		// komutları kapalı; --local-infile=0: LOAD DATA LOCAL yerel dosya okuyamaz.
		args = []string{"--defaults-file=" + optFile, "--batch", "--binary-mode", "--local-infile=0", "--default-character-set=utf8mb4"}
		if t.name != "" {
			args = append(args, "--database="+t.name)
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = toolEnv(a.St.Dir(), t.p, t.name)
	cmd.Dir = filepath.Join(a.St.Dir(), "tmp")
	os.MkdirAll(cmd.Dir, 0o700)
	out := &tailBuffer{n: outputTail}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Stdin = stdin
	err = cmd.Run()
	res := &ImportResult{OK: err == nil, Output: out.String()}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		res.OK, res.Error = false, "içe aktarma zaman aşımına uğradı (10 dk)"
	case lr.exceeded:
		res.OK, res.Error = false, "açılmış dosya 1 GB sınırını aşıyor"
	case err != nil && pg && strings.Contains(res.Output, "invalid command \\restrict"):
		res.Error = "psql sürümü güvenli içe aktarmayı (\\restrict) desteklemiyor; psql'i güncelleyin (en az 13.22, 14.19, 15.14, 16.10 veya 17.6)"
	case err != nil:
		res.Error = tool + " başarısız: " + err.Error()
	}
	return res, nil
}

// restrictKey psql \restrict için tahmin edilemez anahtar (harf ve rakam).
func restrictKey() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "k" + hex.EncodeToString(b)
}

// restrictLineRe pg_dump'ın yazdığı \restrict / \unrestrict satırları.
var restrictLineRe = regexp.MustCompile(`^\\(un)?restrict[ \t]+[A-Za-z0-9]+[ \t]*\r?\n?$`)

// restrictFilter girişteki tam satır \restrict / \unrestrict komutlarını atar
// (bizim \restrict'imiz etkinken psql bunları reddeder). Diğer her şey olduğu
// gibi geçer; atlanmayan bir \unrestrict yanlış anahtarla hata verip içe aktarmayı durdurur.
type restrictFilter struct {
	br        *bufio.Reader
	pending   []byte
	lineStart bool
	err       error
}

func newRestrictFilter(r io.Reader) *restrictFilter {
	return &restrictFilter{br: bufio.NewReaderSize(r, 64<<10), lineStart: true}
}

func (f *restrictFilter) Read(p []byte) (int, error) {
	for len(f.pending) == 0 {
		if f.err != nil {
			return 0, f.err
		}
		line, err := f.br.ReadSlice('\n')
		complete := err == nil || (err == io.EOF && len(line) > 0)
		if err != nil && err != bufio.ErrBufferFull {
			f.err = err
		}
		if f.lineStart && complete && restrictLineRe.Match(line) {
			line = nil
		}
		f.lineStart = err == nil
		f.pending = append(f.pending[:0], line...)
	}
	n := copy(p, f.pending)
	f.pending = f.pending[n:]
	return n, nil
}
