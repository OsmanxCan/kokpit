package security

import (
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/nginx"
)

func TestNginxDefaultCheck(t *testing.T) {
	if _, ok := nginxDefaultCheck(nginx.DefaultStatus{}); ok {
		t.Fatal("nginx yokken kontrol eklenmemeli")
	}
	exposed := nginx.DefaultSite{Port: 443, Addr: "*", File: "/etc/nginx/sites-enabled/canos.conf", ServerNames: []string{"canos.example.com"}}
	c, ok := nginxDefaultCheck(nginx.DefaultStatus{Nginx: true, Sites: []nginx.DefaultSite{exposed}, Exposed: []nginx.DefaultSite{exposed}})
	if !ok || c.OK || c.Action != "nginx_default" || !strings.Contains(c.Detail, "443: canos.conf (canos.example.com)") {
		t.Fatalf("%+v", c)
	}
	safe := nginx.DefaultSite{Port: 80, Addr: "*", Reject: true, IsKokpit: true}
	c, ok = nginxDefaultCheck(nginx.DefaultStatus{Nginx: true, Installed: true, Sites: []nginx.DefaultSite{safe}, Exposed: []nginx.DefaultSite{}})
	if !ok || !c.OK {
		t.Fatalf("%+v", c)
	}
}
