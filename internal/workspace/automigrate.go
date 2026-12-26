package workspace

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
)

// AutoMigrate, daha önce kurulmuş bir çalışma alanı veritabanını Kokpit güncellendikten sonra
// yeni şema sürümüne taşır. Böylece güncellemeden sonra yöneticinin "Kur / Güncelle"ye basması
// gerekmez. Hiç kurulmamış (şema sürümü 0) veritabanlarına dokunmaz; ilk kurulum her zaman
// yöneticinin Setup çağrısıyla, yetki kontrolüyle yapılır. Hata olursa sadece loglanır;
// durum kartı ayrıntıyı gösterir ve yönetici Setup ile tekrar deneyebilir.
func (m *Manager) AutoMigrate(ctx context.Context) {
	connID := m.connID()
	if connID == "" {
		return
	}
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	p, err := m.st.Params(connID)
	if err != nil || p.ReadOnly {
		return
	}
	pg := p.Engine == dbconn.Postgres
	err = m.withDB(ctx, connID, func(db *sql.DB, _ dbconn.Params) error {
		cur, err := currentVersion(ctx, db, pg)
		if err != nil || cur == 0 || cur >= Latest() {
			return err
		}
		to, err := migrate(ctx, db, pg, migrations, m.now, m.userDirectory())
		if err == nil {
			log.Printf("çalışma alanı veritabanı şema sürümü %d → %d güncellendi", cur, to)
		}
		return err
	})
	if err != nil {
		log.Printf("çalışma alanı veritabanı otomatik güncellenemedi: %v", err)
	}
	m.Invalidate()
}

// StartAutoMigrate açılışta (veritabanı henüz hazır değilse birkaç kez tekrar deneyerek) AutoMigrate çalıştırır.
func (m *Manager) StartAutoMigrate() {
	go func() {
		for i := 0; i < 5; i++ {
			m.AutoMigrate(context.Background())
			if st := m.Status(context.Background()); st.Ready || m.connID() == "" {
				return
			}
			time.Sleep(time.Duration(i+1) * 30 * time.Second)
		}
	}()
}
