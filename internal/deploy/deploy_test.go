package deploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func wait(t *testing.T, e *Engine, id string) Run {
	t.Helper()
	var log strings.Builder
	e.Follow(context.Background(), id, func(b []byte) error { log.Write(b); return nil })
	for i := 0; i < 100; i++ {
		if r, _ := e.Run(id); r.Status != "running" {
			t.Logf("log:\n%s", log.String())
			return r
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("deploy bitmedi")
	return Run{}
}

func TestDeploy(t *testing.T) {
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin.git")
	work := filepath.Join(tmp, "work")
	app := filepath.Join(tmp, "app")
	sh(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
	sh(t, tmp, "git", "clone", "-q", origin, work)
	os.WriteFile(filepath.Join(work, "surum.txt"), []byte("1"), 0o644)
	sh(t, work, "git", "add", ".")
	sh(t, work, "git", "commit", "-q", "-m", "ilk sürüm")
	sh(t, work, "git", "push", "-q", "origin", "HEAD:main")
	sh(t, tmp, "git", "clone", "-q", "-b", "main", origin, app)
	c1 := sh(t, app, "git", "rev-parse", "HEAD")

	// yeni sürüm
	os.WriteFile(filepath.Join(work, "surum.txt"), []byte("2"), 0o644)
	sh(t, work, "git", "commit", "-qam", "ikinci sürüm")
	sh(t, work, "git", "push", "-q", "origin", "HEAD:main")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()

	e, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restarted := 0
	e.Restart = func(string) error { restarted++; return nil }
	var fmu sync.Mutex
	var finished []string
	e.OnFinish = func(ev Event) { fmu.Lock(); finished = append(finished, ev.Run.Status); fmu.Unlock() }
	p, err := e.Save(Project{Name: "Uygulama", Dir: app, Branch: "main", PM2: "app",
		Steps: []Step{{Cmd: "cat surum.txt > derlendi.txt"}}, HealthURL: srv.URL, AutoRollback: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.Start(p.ID, Options{Trigger: "panel", User: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Start(p.ID, Options{}); err != ErrBusy {
		t.Errorf("aynı anda iki deploy başladı: %v", err)
	}
	r = wait(t, e, r.ID)
	if r.Status != "ok" || r.From != c1 || r.Message != "ikinci sürüm" || restarted != 1 {
		t.Fatalf("deploy: %+v restart=%d", r, restarted)
	}
	if b, _ := os.ReadFile(filepath.Join(app, "derlendi.txt")); string(b) != "2" {
		t.Fatalf("adım çalışmadı: %q", b)
	}

	// hatalı sürüm → otomatik geri alma
	os.WriteFile(filepath.Join(work, "surum.txt"), []byte("3"), 0o644)
	sh(t, work, "git", "commit", "-qam", "bozuk sürüm")
	sh(t, work, "git", "push", "-q", "origin", "HEAD:main")
	p.Steps = []Step{{Name: "derle", Cmd: `test "$(cat surum.txt)" != 3 && cat surum.txt > derlendi.txt`}}
	p, _ = e.Save(p)
	r2, _ := e.Start(p.ID, Options{Trigger: "telegram"})
	r2 = wait(t, e, r2.ID)
	if r2.Status != "rolled_back" || !strings.Contains(r2.Error, "derle") {
		t.Fatalf("geri alma: %+v", r2)
	}
	if b, _ := os.ReadFile(filepath.Join(app, "surum.txt")); string(b) != "2" {
		t.Fatalf("geri alınmadı: %q", b)
	}

	// elle eski sürüme dönüş
	r3, _ := e.Start(p.ID, Options{Target: c1})
	r3 = wait(t, e, r3.ID)
	if r3.Status != "ok" || r3.To != c1 {
		t.Fatalf("elle geri alma: %+v", r3)
	}

	// commit edilmemiş değişiklik varsa durur
	os.WriteFile(filepath.Join(app, "surum.txt"), []byte("elle"), 0o644)
	r4, _ := e.Start(p.ID, Options{})
	r4 = wait(t, e, r4.ID)
	if r4.Status != "failed" || !strings.Contains(r4.Error, "commit edilmemiş") {
		t.Fatalf("kirli klasör: %+v", r4)
	}
	time.Sleep(200 * time.Millisecond)
	fmu.Lock()
	defer fmu.Unlock()
	if len(finished) != 4 || len(e.Runs(p.ID, 10)) != 4 {
		t.Fatalf("bildirimler: %v", finished)
	}
	if cs, err := e.Commits(p.ID); err != nil || len(cs) < 1 {
		t.Fatalf("commits: %v %v", cs, err)
	}
}

func TestCancel(t *testing.T) {
	e, _ := Open(t.TempDir())
	p, err := e.Save(Project{Name: "Uzun", Dir: t.TempDir(), Steps: []Step{{Cmd: "sleep 30"}}})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.Start(p.ID, Options{})
	time.Sleep(300 * time.Millisecond)
	if err := e.Cancel(r.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r = wait(t, e, r.ID)
	if r.Status != "canceled" || time.Since(start) > 5*time.Second {
		t.Fatalf("iptal: %+v", r)
	}
}

func TestValidate(t *testing.T) {
	d := t.TempDir()
	for _, p := range []Project{
		{Name: "x", Dir: "goreli", Steps: []Step{{Cmd: "ls"}}},
		{Name: "x", Dir: d, Branch: "main"},            // git deposu değil
		{Name: "x", Dir: d, Branch: "--upload-pack=x"}, // zararlı dal adı
		{Name: "x", Dir: d},                            // yapacak bir şey yok
		{Name: "x", Dir: d, PM2: "a; rm -rf /"},        // zararlı pm2 adı
		{Name: "x", Dir: d, PM2: "a", HealthURL: "ftp://x"},
	} {
		if Validate(&p) == nil {
			t.Errorf("kabul edilmemeliydi: %+v", p)
		}
	}
}

func TestValidateRepoURL(t *testing.T) {
	for _, ok := range []string{
		"https://github.com/kullanici/proje.git",
		"https://gitlab.example.com:8443/grup/alt/proje",
		"https://codeberg.org/a/b",
	} {
		if err := ValidateRepoURL(ok); err != nil {
			t.Errorf("%s reddedildi: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"http://github.com/a/b.git",           // https değil
		"git@github.com:a/b.git",              // SSH
		"ssh://git@github.com/a/b.git",        // SSH
		"https://user:tok@github.com/a/b.git", // kimlik bilgisi
		"https://tok@github.com/a/b.git",      // kimlik bilgisi
		"https:///a/b.git",                    // sunucu yok
		"https://github.com",                  // depo yolu yok
		"https://github.com/a/b c.git",        // boşluk
		"https://github.com/a/b\n.git",        // kontrol karakteri
		"https://github.com/a/b.git?x=1",      // sorgu
		"--upload-pack=touch /tmp/x",          // seçenek enjeksiyonu
		"/srv/depo.git",                       // yerel yol (testler dışında)
		"file:///srv/depo.git",
	} {
		if err := ValidateRepoURL(bad); err == nil {
			t.Errorf("kabul edilmemeliydi: %q", bad)
		}
	}
}

// gitWrapper PATH'e git'i saran bir betik koyar; her çağrının argümanlarını argv.log'a,
// GIT_CONFIG_VALUE_0'ın varlığını env.log'a yazar.
func gitWrapper(t *testing.T) (argvLog, envLog string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git yok")
	}
	bin := t.TempDir()
	argvLog, envLog = filepath.Join(bin, "argv.log"), filepath.Join(bin, "env.log")
	script := "#!/bin/sh\necho \"$*\" >> " + argvLog + "\necho \"$GIT_CONFIG_KEY_0=$GIT_CONFIG_VALUE_0\" >> " + envLog + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return
}

func TestCloneWithToken(t *testing.T) {
	allowLocalRepo = true
	defer func() { allowLocalRepo = false }()
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin.git")
	work := filepath.Join(tmp, "work")
	sh(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
	sh(t, tmp, "git", "clone", "-q", origin, work)
	os.WriteFile(filepath.Join(work, "index.txt"), []byte("1"), 0o644)
	sh(t, work, "git", "add", ".")
	sh(t, work, "git", "commit", "-q", "-m", "ilk")
	sh(t, work, "git", "push", "-q", "origin", "HEAD:main")
	argvLog, envLog := gitWrapper(t)

	const token = "github_pat_COKGIZLI123"
	b64 := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	dataDir := t.TempDir()
	e, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(tmp, "app") // henüz yok
	tok := token
	p, err := e.SaveWith(Project{Name: "Klon", Dir: app, Branch: "main", RepoURL: origin, Steps: []Step{{Cmd: "env > ../adim-env.txt"}}},
		SaveOptions{Token: &tok})
	if err != nil {
		t.Fatal(err)
	}
	if !p.TokenSet || !NeedsClone(p) {
		t.Fatalf("%+v", p)
	}
	if b, _ := json.Marshal(e.Projects()); strings.Contains(string(b), token) || strings.Contains(string(b), "tokens") {
		t.Fatalf("token API'ye sızdı: %s", b)
	}
	r, err := e.Start(p.ID, Options{Clone: true, Trigger: "panel"})
	if err != nil {
		t.Fatal(err)
	}
	r = wait(t, e, r.ID)
	if r.Status != "ok" || r.Kind != "clone" || r.Message != "ilk" {
		t.Fatalf("klon: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(app, "index.txt")); string(b) != "1" {
		t.Fatal("klonlanmadı")
	}
	if _, err := os.Stat(filepath.Join(tmp, "adim-env.txt")); err == nil {
		t.Fatal("sadece klon işleminde adımlar çalışmamalı")
	}
	if _, err := e.Start(p.ID, Options{Clone: true}); err == nil {
		t.Fatal("dolu klasöre ikinci klon başladı")
	}

	// yeni sürüm → deploy (fetch token'la)
	os.WriteFile(filepath.Join(work, "index.txt"), []byte("2"), 0o644)
	sh(t, work, "git", "commit", "-qam", "ikinci")
	sh(t, work, "git", "push", "-q", "origin", "HEAD:main")
	r2, _ := e.Start(p.ID, Options{})
	r2 = wait(t, e, r2.ID)
	if r2.Status != "ok" || r2.Message != "ikinci" {
		t.Fatalf("deploy: %+v", r2)
	}

	// token hiçbir yerde düz metin (veya başlık olarak) görünmemeli
	argv, _ := os.ReadFile(argvLog)
	if !strings.Contains(string(argv), "clone") || !strings.Contains(string(argv), "fetch") {
		t.Fatalf("git çağrıları yakalanmadı: %s", argv)
	}
	envs, _ := os.ReadFile(envLog)
	if !strings.Contains(string(envs), "http.extraHeader=Authorization: Basic "+b64) {
		t.Fatalf("token git'e ortam değişkeniyle verilmedi: %s", envs)
	}
	stepEnv, _ := os.ReadFile(filepath.Join(tmp, "adim-env.txt"))
	logs := ""
	for _, run := range []Run{r, r2} {
		b, _ := os.ReadFile(filepath.Join(dataDir, "deploy", run.ID+".log"))
		logs += string(b)
	}
	stored, _ := os.ReadFile(filepath.Join(dataDir, "deploy.json"))
	gitCfg, _ := os.ReadFile(filepath.Join(app, ".git", "config"))
	for name, content := range map[string]string{"argv": string(argv), "adım ortamı": string(stepEnv), "log": logs,
		"deploy.json": string(stored), ".git/config": string(gitCfg)} {
		if strings.Contains(content, token) || strings.Contains(content, b64) {
			t.Errorf("token %s içinde görünüyor", name)
		}
	}
	if len(stepEnv) == 0 || strings.Contains(string(stepEnv), "GIT_CONFIG") {
		t.Errorf("adım ortamı: %s", stepEnv)
	}
	if !strings.Contains(string(stored), `"tokens"`) {
		t.Error("şifreli token kaydedilmedi")
	}

	// token korunur, sonra silinir
	p.Name = "Klon 2"
	if p, _ = e.SaveWith(p, SaveOptions{}); !p.TokenSet {
		t.Fatal("düzenlemede token kayboldu")
	}
	if p, _ = e.SaveWith(p, SaveOptions{ClearToken: true}); p.TokenSet {
		t.Fatal("token silinmedi")
	}
}

func TestCloneRefusals(t *testing.T) {
	allowLocalRepo = true
	defer func() { allowLocalRepo = false }()
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin.git")
	other := filepath.Join(tmp, "baska.git")
	sh(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
	sh(t, tmp, "git", "init", "-q", "--bare", "-b", "main", other)
	e, _ := Open(t.TempDir())

	// dolu ve git deposu olmayan klasör
	full := filepath.Join(tmp, "dolu")
	os.Mkdir(full, 0o755)
	os.WriteFile(filepath.Join(full, "a.txt"), []byte("x"), 0o644)
	if _, err := e.Save(Project{Name: "x", Dir: full, Branch: "main", RepoURL: origin}); err == nil || !strings.Contains(err.Error(), "git deposu değil") {
		t.Fatalf("dolu klasör: %v", err)
	}
	// başka bir depoya bağlı klasör
	repo := filepath.Join(tmp, "repo")
	sh(t, tmp, "git", "clone", "-q", other, repo)
	if _, err := e.Save(Project{Name: "x", Dir: repo, Branch: "main", RepoURL: origin}); err == nil || !strings.Contains(err.Error(), "başka bir depoya") {
		t.Fatalf("farklı origin: %v", err)
	}
	// aynı depo (.git eki farkı önemsiz) kabul edilir
	if _, err := e.Save(Project{Name: "x", Dir: repo, Branch: "main", RepoURL: other + "/"}); err != nil {
		t.Fatalf("aynı origin: %v", err)
	}
	// üst klasörü olmayan yol
	if _, err := e.Save(Project{Name: "x", Dir: filepath.Join(tmp, "yok", "app"), Branch: "main", RepoURL: origin}); err == nil {
		t.Fatal("üst klasör yokken kabul edildi")
	}
	// dal adı zorunlu
	if _, err := e.Save(Project{Name: "x", Dir: filepath.Join(tmp, "yeni"), RepoURL: origin}); err == nil {
		t.Fatal("dal olmadan kabul edildi")
	}
	// token: depo adresi olmadan kabul edilmez; boşluk içeremez
	tok := "abc"
	if _, err := e.SaveWith(Project{Name: "x", Dir: tmp, Steps: []Step{{Cmd: "true"}}}, SaveOptions{Token: &tok}); err == nil {
		t.Fatal("depo adresi olmadan token kabul edildi")
	}
	bad := "abc def"
	if _, err := e.SaveWith(Project{Name: "x", Dir: filepath.Join(tmp, "yeni"), Branch: "main", RepoURL: origin}, SaveOptions{Token: &bad}); err == nil {
		t.Fatal("boşluklu token kabul edildi")
	}
	// klonlama başarısız → oluşturulan klasör temizlenir
	p, err := e.Save(Project{Name: "x", Dir: filepath.Join(tmp, "yeni"), Branch: "yok-boyle-dal", RepoURL: origin})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.Start(p.ID, Options{Clone: true})
	r = wait(t, e, r.ID)
	if r.Status != "failed" || !strings.Contains(r.Error, "git clone") {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(p.Dir); err == nil {
		t.Fatal("başarısız klondan sonra klasör kaldı")
	}
}

func TestAuthEnvScopedToHost(t *testing.T) {
	env := authEnv("https://github.com/a/b.git", "", "tok")
	if len(env) != 3 || env[1] != "GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader" || strings.Contains(env[2], "tok") {
		t.Fatalf("%q", env)
	}
	if e := authEnv("https://bitbucket.org/a/b.git", "osman", "tok"); !strings.Contains(strings.Join(e, " "), base64.StdEncoding.EncodeToString([]byte("osman:tok"))) {
		t.Fatalf("özel kullanıcı adı kullanılmadı: %v", e)
	}
	if authEnv("https://github.com/a/b.git", "", "") != nil {
		t.Fatal("token yokken ortam eklendi")
	}
}
