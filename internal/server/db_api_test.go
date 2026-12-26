package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbapp"
)

func TestDBRoutesRegistered(t *testing.T) {
	app, err := dbapp.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := (&Server{DB: app}).Handler() // desen çakışması olursa burada panik olur
	for _, rt := range [][2]string{
		{"GET", "/api/db/connections"}, {"POST", "/api/db/test"}, {"GET", "/api/db/tools"},
		{"GET", "/api/db/abc/databases"}, {"POST", "/api/db/abc/query"}, {"DELETE", "/api/db/abc/saved/x"},
		{"GET", "/api/db/abc/dump"}, {"POST", "/api/db/abc/import"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(rt[0], rt[1], nil))
		if rec.Code != http.StatusUnauthorized { // oturum yok → kimlik doğrulama ara katmanı
			t.Errorf("%s %s: %d", rt[0], rt[1], rec.Code)
		}
	}
}

func TestDBErrFormat(t *testing.T) {
	rec := httptest.NewRecorder()
	pos := 7
	dbErr(rec, &dbapp.QueryError{Msg: "sözdizimi", Position: &pos, Statement: "SELEC 1"})
	var qe map[string]any
	json.Unmarshal(rec.Body.Bytes(), &qe)
	if rec.Code != 400 || qe["error"] != "sözdizimi" || qe["position"] != float64(7) || qe["statement"] != "SELEC 1" {
		t.Fatalf("sorgu hatası: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	dbErr(rec, &dbapp.Error{Code: 501, Msg: "pg_dump kurulu değil", Hint: "sudo apt install postgresql-client"})
	var m map[string]string
	json.Unmarshal(rec.Body.Bytes(), &m)
	if rec.Code != 501 || m["hint"] == "" || m["error"] == "" {
		t.Fatalf("ipucu: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	dbErr(rec, errors.New("sürücü hatası"))
	if rec.Code != 400 {
		t.Fatal(rec.Code)
	}
}
