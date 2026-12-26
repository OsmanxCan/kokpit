package dbapp

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestResult bağlantı testi sonucu.
type TestResult struct {
	OK          bool     `json:"ok"`
	Version     string   `json:"version"`
	LatencyMs   int64    `json:"latencyMs"`
	CurrentUser string   `json:"currentUser"`
	Privileges  []string `json:"privileges"`
	CanWrite    bool     `json:"canWrite"`
	Error       string   `json:"error,omitempty"`
	Hint        string   `json:"hint,omitempty"`
}

var grantPwRe = regexp.MustCompile(`(?i)(IDENTIFIED\s+(?:VIA\s+\S+\s+(?:USING|AS)\s+|BY\s+PASSWORD\s+|WITH\s+\S+\s+AS\s+|BY\s+))('(?:[^'\\]|\\.)*'|\S+)`)

// Test kayıtsız bir bağlantıyı dener (havuz kullanmaz).
func Test(ctx context.Context, p dbconn.Params) TestResult {
	res := TestResult{Privileges: []string{}}
	ctx, cancel := context.WithTimeout(ctx, dbconn.ConnectTimeout+7*time.Second)
	defer cancel()
	db, err := dbconn.OpenDB(p, "")
	if err != nil {
		res.Error, res.Hint = err.Error(), Hint(err, p)
		return res
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	start := time.Now()
	if err := db.PingContext(ctx); err != nil {
		res.Error, res.Hint = err.Error(), Hint(err, p)
		return res
	}
	res.LatencyMs = time.Since(start).Milliseconds()
	conn, err := db.Conn(ctx)
	if err != nil {
		res.Error, res.Hint = err.Error(), Hint(err, p)
		return res
	}
	defer conn.Close()
	if p.Engine == dbconn.Postgres {
		var super, createdb, createrole, dbCreate, canWrite bool
		var dbname string
		err = conn.QueryRowContext(ctx, `SELECT current_setting('server_version'), current_user::text, current_database()::text,
			r.rolsuper, r.rolcreatedb, r.rolcreaterole, has_database_privilege(current_database(), 'CREATE'),
			r.rolsuper OR EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema')
				AND has_table_privilege(c.oid, 'INSERT,UPDATE,DELETE'))
			OR EXISTS (SELECT 1 FROM pg_namespace n WHERE n.nspname NOT LIKE 'pg\_%' AND n.nspname <> 'information_schema'
				AND has_schema_privilege(n.oid, 'CREATE'))
			FROM pg_roles r WHERE r.rolname = current_user`).Scan(&res.Version, &res.CurrentUser, &dbname, &super, &createdb, &createrole, &dbCreate, &canWrite)
		if err != nil {
			res.Error, res.Hint = err.Error(), Hint(err, p)
			return res
		}
		res.Version = "PostgreSQL " + res.Version
		if super {
			res.Privileges = append(res.Privileges, "SUPERUSER")
		}
		if createdb {
			res.Privileges = append(res.Privileges, "CREATEDB")
		}
		if createrole {
			res.Privileges = append(res.Privileges, "CREATEROLE")
		}
		res.Privileges = append(res.Privileges, "CONNECT ("+dbname+")")
		if dbCreate {
			res.Privileges = append(res.Privileges, "CREATE ("+dbname+")")
		}
		if rows, err := conn.QueryContext(ctx, `SELECT b.rolname FROM pg_auth_members m JOIN pg_roles b ON b.oid = m.roleid
			JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = current_user ORDER BY 1 LIMIT 20`); err == nil {
			for rows.Next() {
				var n string
				if rows.Scan(&n) == nil {
					res.Privileges = append(res.Privileges, "üye: "+n)
				}
			}
			rows.Close()
		}
		res.CanWrite = canWrite
	} else {
		if err := conn.QueryRowContext(ctx, "SELECT VERSION(), CURRENT_USER()").Scan(&res.Version, &res.CurrentUser); err != nil {
			res.Error, res.Hint = err.Error(), Hint(err, p)
			return res
		}
		if rows, err := conn.QueryContext(ctx, "SHOW GRANTS"); err == nil {
			for rows.Next() {
				var g string
				if rows.Scan(&g) == nil {
					// MariaDB şifre özetini de gösterir: gizle
					g = grantPwRe.ReplaceAllString(g, "${1}'***'")
					res.Privileges = append(res.Privileges, g)
					if grantCanWrite(g) {
						res.CanWrite = true
					}
				}
			}
			rows.Close()
		}
	}
	res.OK = true
	return res
}

// grantCanWrite bir GRANT satırındaki yetkiler (ON'dan önceki kısım) yazma içeriyor mu?
// "GRANT USAGE", sadece SELECT ve rol/proxy satırları yazma sayılmaz.
func grantCanWrite(g string) bool {
	up := strings.ToUpper(g)
	if !strings.HasPrefix(up, "GRANT ") || strings.HasPrefix(up, "GRANT PROXY") {
		return false
	}
	on := strings.Index(up, " ON ")
	if on < 0 {
		return false // rol ataması: GRANT `rol` TO ...
	}
	privs := up[len("GRANT "):on]
	for _, p := range strings.Split(privs, ",") {
		p = strings.TrimSpace(p)
		if i := strings.IndexByte(p, '('); i >= 0 { // sütun yetkisi: UPDATE (a, b)
			p = strings.TrimSpace(p[:i])
		}
		switch p {
		case "ALL", "ALL PRIVILEGES", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "INDEX", "CREATE VIEW", "TRIGGER", "DELETE HISTORY":
			return true
		}
	}
	return false
}

// Hint bağlantı hatası için Türkçe ipucu.
func Hint(err error, p dbconn.Params) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	remote := "Hosting veritabanıysa hosting panelinde uzaktan erişimi açın ve \"Remote MySQL\" (Uzak MySQL) listesine Kokpit sunucusunun IP adresini ekleyin."
	if p.Engine == dbconn.Postgres {
		remote = "Uzak sunucuda postgresql.conf içinde listen_addresses ve pg_hba.conf içinde Kokpit sunucusunun IP'si için izin olmalı; güvenlik duvarında port açık olmalı."
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		switch me.Number {
		case 1045:
			return "Kullanıcı adı veya şifre hatalı ya da bu kullanıcının Kokpit sunucusunun IP adresinden bağlanmasına izin verilmiyor. " + remote
		case 1130:
			return "Sunucu bu IP adresinden bağlantıya izin vermiyor. " + remote
		case 1049:
			return "Veritabanı bulunamadı: adı kontrol edin (hostinglerde genelde kullaniciadi_veritabani biçimindedir) veya boş bırakın."
		case 1044:
			return "Kullanıcının bu veritabanına erişim yetkisi yok."
		case 3159:
			return "Sunucu şifreli bağlantı (SSL/TLS) istiyor: TLS modunu \"zorunlu\" veya \"doğrulamalı\" yapın."
		case 1040:
			return "Sunucuda bağlantı sınırı dolmuş; biraz sonra tekrar deneyin."
		}
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "28P01":
			return "Kullanıcı adı veya şifre hatalı."
		case "28000":
			if strings.Contains(msg, "role") && strings.Contains(msg, "does not exist") {
				return "Kullanıcı (rol) bulunamadı: kullanıcı adını kontrol edin."
			}
			if strings.Contains(msg, "no encryption") || strings.Contains(msg, "ssl off") {
				return "Sunucu şifreli bağlantı (SSL/TLS) istiyor: TLS modunu \"zorunlu\" veya \"doğrulamalı\" yapın."
			}
			return "pg_hba.conf bu kullanıcı/IP/veritabanı için izin vermiyor. " + remote
		case "3D000":
			return "Veritabanı bulunamadı: adı kontrol edin veya boş bırakın (varsayılan: postgres)."
		case "53300":
			return "Sunucuda bağlantı sınırı dolmuş; biraz sonra tekrar deneyin."
		}
	}
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) || strings.Contains(msg, "no such host") || strings.Contains(msg, "server misbehaving"):
		return "Sunucu adı çözümlenemedi: adresi kontrol edin."
	case strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return "Sunucu sertifikası doğrulanamadı (süresi dolmuş, kendinden imzalı veya ad uyuşmuyor). Sertifika doğrulaması olmadan şifreli bağlantı için TLS modunu \"zorunlu\" yapın."
	case strings.Contains(msg, "tls requested but server does not support") || strings.Contains(msg, "server refused tls") || strings.Contains(msg, "server does not support ssl") || strings.Contains(msg, "ssl is not enabled") || strings.Contains(msg, "ssl not supported"):
		return "Sunucu şifreli bağlantıyı (TLS) desteklemiyor: TLS modunu \"tercih edilir\" veya \"kapalı\" yapın."
	case strings.Contains(msg, "requires secure transport") || strings.Contains(msg, "ssl required") || strings.Contains(msg, "no encryption"):
		return "Sunucu şifreli bağlantı (SSL/TLS) istiyor: TLS modunu \"zorunlu\" veya \"doğrulamalı\" yapın."
	case strings.Contains(msg, "connection refused"):
		return "Bağlantı reddedildi: port kapalı veya veritabanı sadece localhost'u dinliyor (MySQL'de bind-address, PostgreSQL'de listen_addresses). " + remote
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "no route to host") || strings.Contains(msg, "network is unreachable"):
		return "Sunucuya ulaşılamadı (zaman aşımı): güvenlik duvarı portu engelliyor olabilir. " + remote
	case strings.Contains(msg, "access denied"):
		return "Erişim reddedildi: kullanıcı adı/şifreyi ve bu IP'den bağlanma iznini kontrol edin. " + remote
	case strings.Contains(msg, "password authentication failed"):
		return "Kullanıcı adı veya şifre hatalı."
	case strings.Contains(msg, "does not exist") && strings.Contains(msg, "database"):
		return "Veritabanı bulunamadı: adı kontrol edin."
	case strings.Contains(msg, "eof") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "bad connection"):
		return "Bağlantı sunucu tarafından kesildi: port doğru mu (MySQL 3306, PostgreSQL 5432) ve TLS ayarı sunucuyla uyumlu mu kontrol edin."
	}
	return ""
}
