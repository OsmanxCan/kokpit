package portscan

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestNflogLive(t *testing.T) {
	if os.Getenv("KOKPIT_TEST_NFLOG") == "" {
		t.Skip("KOKPIT_TEST_NFLOG yok")
	}
	c, err := openNflog(nflogGroup)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rule := []string{"INPUT", "-i", "lo", "-p", "tcp", "--dport", "39999", "-j", "NFLOG", "--nflog-group", "6464", "--nflog-prefix", "kokpit-tarama"}
	if out, err := exec.Command("iptables", append([]string{"-I"}, rule...)...).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	defer exec.Command("iptables", append([]string{"-D"}, rule...)...).Run()
	got := make(chan Packet, 4)
	go c.read(func(p Packet) { got <- p })
	net.DialTimeout("tcp", "127.0.0.1:39999", time.Second)
	select {
	case p := <-got:
		if p.Port != 39999 || p.Kind != "SYN" || p.Src != "127.0.0.1" {
			t.Fatalf("%+v", p)
		}
		t.Logf("%+v", p)
	case <-time.After(5 * time.Second):
		t.Fatal("paket gelmedi")
	}
}

func TestEnsureLogRuleLive(t *testing.T) {
	if os.Getenv("KOKPIT_TEST_NFLOG") == "" {
		t.Skip("KOKPIT_TEST_NFLOG yok")
	}
	const ch = "ufw-after-logging-input"
	exec.Command("iptables", "-N", ch).Run()
	defer func() { exec.Command("iptables", "-F", ch).Run(); exec.Command("iptables", "-X", ch).Run() }()
	if out, err := exec.Command("iptables", append([]string{"-A", ch}, legacyRuleArgs[0]...)...).CombinedOutput(); err != nil {
		t.Skip("hashlimit yok: " + string(out))
	}
	exec.Command("iptables", append([]string{"-A", ch}, legacyRuleArgs[0]...)...).Run() // iki kez eklenmiş olsun
	st := EnsureLogRule(true, nflogRuleArgs, append([][]string{logRuleArgs}, legacyRuleArgs...)...)
	out, _ := exec.Command("iptables", "-S", ch).CombinedOutput()
	t.Logf("%s\n%s", st, out)
	if st != "aktif" || exec.Command("iptables", append([]string{"-C", ch}, legacyRuleArgs[0]...)...).Run() == nil ||
		exec.Command("iptables", append([]string{"-C", ch}, nflogRuleArgs...)...).Run() != nil {
		t.Fatal("kural geçişi hatalı")
	}
	if EnsureLogRule(false, nflogRuleArgs) != "kapalı" || exec.Command("iptables", append([]string{"-C", ch}, nflogRuleArgs...)...).Run() == nil {
		t.Fatal("kapatma hatalı")
	}
}
