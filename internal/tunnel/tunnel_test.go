package tunnel

import (
	"strings"
	"testing"
)

const sample = `tunnel: 6ff42ae2-765d-4adf-8112-31c55c1551ef
credentials-file: /root/.cloudflared/6ff42ae2-765d-4adf-8112-31c55c1551ef.json

# panel
ingress:
  - hostname: panel.example.com
    service: http://localhost:3100
  - hostname: "repo.example.com"
    service: http://localhost:80   # nginx
  - service: http_status:404
`

func TestParseAndEdit(t *testing.T) {
	c := Parse(sample)
	if c.TunnelID != "6ff42ae2-765d-4adf-8112-31c55c1551ef" || len(c.Rules) != 3 || c.Rules[1].Hostname != "repo.example.com" || c.Rules[1].Service != "http://localhost:80" {
		t.Fatalf("%+v", c)
	}
	out, err := c.WithRule("app.example.com", "http://localhost:80")
	if err != nil {
		t.Fatal(err)
	}
	want := "  - hostname: app.example.com\n    service: http://localhost:80\n  - service: http_status:404"
	if !strings.Contains(out, want) || !strings.Contains(out, "# panel") {
		t.Fatalf("ekleme:\n%s", out)
	}
	c2 := Parse(out)
	if len(c2.Rules) != 4 || c2.Rules[2].Hostname != "app.example.com" || c2.Rules[3].Hostname != "" {
		t.Fatalf("tekrar okuma: %+v", c2.Rules)
	}
	back, err := c2.WithoutRule("app.example.com")
	if err != nil || back != sample {
		t.Fatalf("kaldırma:\n%q\n%q\n%v", back, sample, err)
	}
	if _, err := c.WithRule("panel.example.com", "http://localhost:80"); err == nil {
		t.Error("var olan kural tekrar eklendi")
	}
	for _, bad := range [][2]string{{"x", "http://localhost:80"}, {"a.example.com", "http://evil.com"}, {"a.example.com", "http://localhost:80\n  - hostname: x"}} {
		if _, err := c.WithRule(bad[0], bad[1]); err == nil {
			t.Errorf("kabul edildi: %v", bad)
		}
	}
	// her şeyi yakalayan kural yoksa
	if _, err := Parse("tunnel: x\ningress:\n  - hostname: a.b.com\n    service: http://localhost:1\n").WithRule("c.b.com", "http://localhost:2"); err == nil {
		t.Error("catch-all olmadan eklendi")
	}
}

func TestUUIDAndRemote(t *testing.T) {
	if u := Parse(sample).UUID(); u != "6ff42ae2-765d-4adf-8112-31c55c1551ef" {
		t.Errorf("uuid: %q", u)
	}
	// tunnel: alanında ad yazıyorsa kimlik bilgi dosyasından bulunur
	c := Parse("tunnel: sunucum\ncredentials-file: /root/.cloudflared/6FF42AE2-765D-4ADF-8112-31C55C1551EF.json\ningress:\n  - service: http_status:404\n")
	if c.TunnelID != "sunucum" || c.UUID() != "6ff42ae2-765d-4adf-8112-31c55c1551ef" {
		t.Errorf("addan uuid: %+v %q", c, c.UUID())
	}
	if Parse("tunnel: sunucum\ningress:\n  - service: http_status:404\n").UUID() != "" {
		t.Error("uuid uyduruldu")
	}
	unitTok := "[Service]\nExecStart=/usr/bin/cloudflared --no-autoupdate tunnel run --token eyJhIjoi\n"
	unitCfg := "[Service]\nExecStart=/usr/bin/cloudflared --no-autoupdate --config /etc/cloudflared/config.yml tunnel run\n"
	if !remoteManagedUnit(unitTok) || remoteManagedUnit(unitCfg) || remoteManagedUnit("") {
		t.Error("token ile yönetilen tünel tespiti")
	}
	if configPathFrom(unitCfg) != "/etc/cloudflared/config.yml" || configPathFrom(`ExecStart=cloudflared --config="/opt/cf/c.yml" tunnel run`) != "/opt/cf/c.yml" {
		t.Error("config yolu")
	}
}

func TestWildcardAndNested(t *testing.T) {
	src := `tunnel: x
ingress:
  - hostname: panel.example.com
    service: http://localhost:3100
    originRequest:
      access:
        audTag:
          - abc123
  - hostname: "*.example.com"
    service: http://localhost:8080
  - service: http_status:404
`
	c := Parse(src)
	if len(c.Rules) != 3 || c.Rules[0].Service != "http://localhost:3100" || c.Rules[1].Hostname != "*.example.com" {
		t.Fatalf("iç içe liste madde sayıldı: %+v", c.Rules)
	}
	out, err := c.WithRule("app.example.com", "http://localhost:80")
	if err != nil {
		t.Fatal(err)
	}
	c2 := Parse(out)
	if len(c2.Rules) != 4 || c2.Rules[1].Hostname != "app.example.com" || c2.Rules[2].Hostname != "*.example.com" {
		t.Fatalf("yeni kural joker kuralın önüne eklenmedi:\n%s", out)
	}
	back, err := Parse(out).WithoutRule("panel.example.com")
	if err != nil || strings.Contains(back, "abc123") || strings.Contains(back, "panel.example.com") || len(Parse(back).Rules) != 3 {
		t.Fatalf("iç içe alanlarıyla silinmedi:\n%s", back)
	}
	// başka alan adı joker kurala takılmaz → sona eklenir
	out, _ = c.WithRule("app.baska.com", "http://localhost:80")
	if r := Parse(out).Rules; r[2].Hostname != "app.baska.com" {
		t.Fatalf("%+v", r)
	}
}
