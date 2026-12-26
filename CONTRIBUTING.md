# Katkıda Bulunma

Katkıların için teşekkürler! Geliştirme ortamı ve proje yapısı için [GELISTIRME.md](GELISTIRME.md)'ye bak.

- Hata bildirimi veya özellik önerisi için issue aç
- Büyük değişikliklerden önce issue'da konuşalım
- Neyin planlandığını ve neyin bilinçli olarak kapsam dışı bırakıldığını [PLAN.md](PLAN.md)'de görebilirsin
- Güvenlik açıkları için **issue açma**, [SECURITY.md](SECURITY.md)'ye bak
- Go tarafında dış paket eklemekten kaçın. Proje bilerek standart kütüphaneyle yazıldı; tek istisna veritabanı sürücüleri (`go-sql-driver/mysql`, `jackc/pgx`)
- Arayüz metinleri Türkçe, sade ve açık olsun

Pull request göndermeden önce:

```bash
gofmt -l .                     # boş çıktı vermeli
go vet ./... && go test ./...
cd web && npm run build
```
