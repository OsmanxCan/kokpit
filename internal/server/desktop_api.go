package server

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/OsmanxCan/kokpit/internal/store"
)

// Ana ekran tercihleri (1.1). Kimliklerin anlamını arayüz bilir; sunucu sadece
// biçimi ve sınırları denetler, böylece dosyaya keyfi veri yazılamaz.
var desktopID = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

const (
	maxDockItems   = 12
	maxWidgetItems = 16
)

type desktopInput struct {
	Wallpaper string   `json:"wallpaper"`
	Dock      []string `json:"dock"`
	Widgets   []string `json:"widgets"`
}

func cleanIDs(in []string, max int) ([]string, error) {
	if len(in) > max {
		return nil, errors.New("çok fazla öğe")
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, id := range in {
		if !desktopID.MatchString(id) {
			return nil, errors.New("geçersiz öğe")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func (in desktopInput) build() (*store.Desktop, error) {
	if in.Wallpaper != "" && !desktopID.MatchString(in.Wallpaper) {
		return nil, errors.New("geçersiz duvar kağıdı")
	}
	dock, err := cleanIDs(in.Dock, maxDockItems)
	if err != nil {
		return nil, err
	}
	widgets, err := cleanIDs(in.Widgets, maxWidgetItems)
	if err != nil {
		return nil, err
	}
	return &store.Desktop{Wallpaper: in.Wallpaper, Dock: dock, Widgets: widgets}, nil
}

func (s *Server) handleMeDesktop(w http.ResponseWriter, r *http.Request) {
	var req desktopInput
	if !readJSON(w, r, &req) {
		return
	}
	d, err := req.build()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	si := sess(r)
	nu, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		if u.Desktop != nil {
			d.Custom = u.Desktop.Custom
		}
		if d.Wallpaper == wallpaperID && d.Custom == 0 {
			d.Wallpaper = ""
		}
		u.Desktop = d
		return nil
	})
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, nu.Desktop)
}
