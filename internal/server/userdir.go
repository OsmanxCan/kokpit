package server

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/userref"
)

// userDir yerel kullanıcı kaydına dayalı kullanıcı dizini (userref.Dir). Çalışma
// alanı uygulamaları veritabanında kullanıcı kimliği tutar; API sınırında kullanıcı
// adları bununla kimliğe, kimlikler kullanıcı adına ve görünen ada çevrilir.
type userDir struct{ st *store.Store }

func (d userDir) ByID(id string) (string, string, bool) {
	u, ok := d.st.UserByID(id)
	if !ok {
		return "", "", false
	}
	return u.Username, u.DisplayName, true
}

func (d userDir) ByName(name string) (string, bool) {
	u, ok := d.st.User(strings.TrimSpace(name))
	if !ok {
		return "", false
	}
	return u.ID, true
}

// users sunucunun kullanıcı dizini.
func (s *Server) users() userref.Dir { return userDir{s.st} }

// userByID kimliğin kullanıcısı.
func (s *Server) userByID(id string) (store.User, bool) { return s.st.UserByID(id) }

// eligibleFor kimliği verilen kullanıcı aktif ve uygulamada en az "görüntüle" yetkili mi?
// (paylaşım, üyelik ve atama hedefleri için)
func (s *Server) eligibleFor(id, app string) bool {
	x, ok := s.st.UserByID(id)
	return ok && x.Status == store.StatusActive && s.Roles.Resolve(x.Role).Can(app, roles.View)
}

// legacyLocationPrefix 1.0 öncesi "konumu göster" anahtarları (kullanıcı adıyla).
const legacyLocationPrefix = "gallery.showLocation."

// migrateLocalUserState kullanıcı adıyla tutulan yerel ayarları kimliğe taşır: mevcut
// kullanıcıların "konumu göster" ayarı kimlik anahtarına geçer; artık bulunmayan
// kullanıcılarınki silinir (aynı adla açılacak hesap devralmasın). Tekrar çalıştırmak güvenlidir.
func (s *Server) migrateLocalUserState() {
	if s.st == nil {
		return
	}
	ids := s.st.UserIDs()
	for _, k := range s.st.KeysWithPrefix(legacyLocationPrefix) {
		name := strings.TrimPrefix(k, legacyLocationPrefix)
		if userref.IsIDFormat(name) {
			continue // zaten kimlik anahtarı
		}
		if id, ok := ids[name]; ok && s.st.Get(showLocationKey(id)) == "" {
			s.st.Set(showLocationKey(id), s.st.Get(k))
		}
		s.st.DeleteKey(k)
	}
}

// forgetLocalUserState silinen kullanıcının yerel ayarlarını siler.
func (s *Server) forgetLocalUserState(id string) {
	if id != "" {
		s.st.DeleteKey(showLocationKey(id))
	}
}

// newUsernameError yeni kullanıcı adı kurallarına uymuyorsa hata mesajı ("" = uygun).
func (s *Server) newUsernameError(name string) string {
	if !usernameRe.MatchString(name) {
		return "Kullanıcı adı 3–32 karakter olmalı; harf, rakam, nokta, tire ve alt çizgi kullanılabilir"
	}
	if _, exists := s.st.User(name); !exists && userref.ReservedUsername(name) {
		return "Kullanıcı adı \"u_\" ile başlayamaz (kullanıcı kimlikleri için ayrılmış)"
	}
	return ""
}

// removeStaleAvatar yeni oluşturulan kullanıcı adı için diskte kalmış (ör. eski bir
// sürümde silinmiş aynı adlı hesaptan) profil fotoğrafını siler: yeni hesap devralmasın.
func (s *Server) removeStaleAvatar(name string) {
	if s.cfg == nil {
		return
	}
	if p, ok := s.avatarPath(name); ok {
		os.Remove(p)
	}
}

// SweepDeletedUsers başlangıçta, çalışma alanı hazır olunca bir kez silinmiş
// kullanıcılara ait paylaşım, üyelik ve atama kayıtlarını temizler. Hazır değilse
// bir süre aralıklarla yeniden dener.
func (s *Server) SweepDeletedUsers(ctx context.Context) {
	if s.WS == nil || s.st == nil {
		return
	}
	for try := 0; try < 30; try++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(min(try, 1)) * time.Minute):
		}
		if _, ready := s.WS.Info(); !ready {
			continue
		}
		valid := map[string]bool{}
		for _, u := range s.st.Users() {
			valid[u.ID] = true
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		n, err := s.WS.PurgeOrphans(c, valid)
		cancel()
		if err != nil {
			log.Printf("silinmiş kullanıcı taraması: %v", err)
			continue
		}
		if n > 0 {
			log.Printf("silinmiş kullanıcılara ait %d kayıt temizlendi", n)
		}
		return
	}
}
