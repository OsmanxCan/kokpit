package notes

import (
	"context"
	"database/sql"
	"errors"

	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Folder not klasörü (sadece sahibine görünür).
type Folder struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	ParentID *int64 `json:"parentId"`
	Count    int    `json:"count"`
}

// FolderInput klasör oluşturma / düzenleme.
type FolderInput struct {
	Name     string `json:"name"`
	ParentID *int64 `json:"parentId"`
}

func cleanFolderName(n string) (string, error) {
	n = workspace.CleanText(n, MaxFolderName, false)
	if n == "" {
		return "", uerr(400, "Klasör adı gerekli")
	}
	return n, nil
}

// WouldCycle id klasörünün üst klasörü newParent yapılırsa döngü oluşur mu?
// parents: klasör → üst klasör (0 = kök). newParent'tan köke yürür; yolda id
// görülürse (veya kayıtlarda zaten döngü varsa) true.
func WouldCycle(parents map[int64]int64, id, newParent int64) bool {
	seen := map[int64]bool{}
	for p := newParent; p != 0; p = parents[p] {
		if p == id || seen[p] {
			return true
		}
		seen[p] = true
	}
	return false
}

func folderParents(ctx context.Context, q queryer, pg bool, user string) (map[int64]int64, error) {
	rows, err := q.QueryContext(ctx, workspace.Rebind("SELECT id, parent_id FROM kokpit_note_folders WHERE owner = ?", pg), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id int64
		var p sql.NullInt64
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p.Int64
	}
	return out, rows.Err()
}

// Folders kullanıcının klasörleri ve içlerindeki (arşivlenmemiş) not sayısı.
func (s *Service) Folders(ctx context.Context, a Actor) ([]Folder, error) {
	var out []Folder
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		out = []Folder{}
		rows, err := db.QueryContext(ctx, workspace.Rebind(`SELECT f.id, f.name, f.parent_id,
	(SELECT COUNT(*) FROM kokpit_notes n WHERE n.folder_id = f.id AND n.owner = f.owner AND n.archived = FALSE)
FROM kokpit_note_folders f WHERE f.owner = ? ORDER BY f.name, f.id`, pg), a.User)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f Folder
			var p sql.NullInt64
			if err := rows.Scan(&f.ID, &f.Name, &p, &f.Count); err != nil {
				return err
			}
			if p.Valid {
				v := p.Int64
				f.ParentID = &v
			}
			out = append(out, f)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) folder(ctx context.Context, q queryer, pg bool, user string, id int64) (Folder, error) {
	var f Folder
	var p sql.NullInt64
	err := q.QueryRowContext(ctx, workspace.Rebind(`SELECT f.id, f.name, f.parent_id,
	(SELECT COUNT(*) FROM kokpit_notes n WHERE n.folder_id = f.id AND n.owner = f.owner AND n.archived = FALSE)
FROM kokpit_note_folders f WHERE f.id = ? AND f.owner = ?`, pg), id, user).Scan(&f.ID, &f.Name, &p, &f.Count)
	if errors.Is(err, sql.ErrNoRows) {
		return f, errFolderNotFound
	}
	if p.Valid {
		v := p.Int64
		f.ParentID = &v
	}
	return f, err
}

// CreateFolder yeni klasör (edit ≥; üst klasör kendi klasörü olmalı).
func (s *Service) CreateFolder(ctx context.Context, a Actor, in FolderInput) (Folder, error) {
	if !a.canWrite() {
		return Folder{}, errReadOnly
	}
	name, err := cleanFolderName(in.Name)
	if err != nil {
		return Folder{}, err
	}
	var f Folder
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		return withTx(ctx, db, func(tx *sql.Tx) error {
			var n int
			if err := tx.QueryRowContext(ctx, workspace.Rebind("SELECT COUNT(*) FROM kokpit_note_folders WHERE owner = ?", pg), a.User).Scan(&n); err != nil {
				return err
			}
			if n >= MaxFolders {
				return uerr(400, "En fazla 500 klasör oluşturulabilir")
			}
			if in.ParentID != nil {
				if err := ownFolder(ctx, tx, pg, a.User, *in.ParentID); err != nil {
					return err
				}
			}
			id, err := insertID(ctx, tx, pg, "INSERT INTO kokpit_note_folders (owner, name, parent_id, created_at) VALUES (?, ?, ?, ?)", a.User, name, nullInt(in.ParentID), s.now().Unix())
			if err != nil {
				return err
			}
			f, err = s.folder(ctx, tx, pg, a.User, id)
			return err
		})
	})
	return f, err
}

// UpdateFolder klasörü yeniden adlandırır / taşır (döngü oluşturamaz).
func (s *Service) UpdateFolder(ctx context.Context, a Actor, id int64, in FolderInput) (Folder, error) {
	if !a.canWrite() {
		return Folder{}, errReadOnly
	}
	name, err := cleanFolderName(in.Name)
	if err != nil {
		return Folder{}, err
	}
	var f Folder
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		return withTx(ctx, db, func(tx *sql.Tx) error {
			parents, err := folderParents(ctx, tx, pg, a.User)
			if err != nil {
				return err
			}
			if _, ok := parents[id]; !ok {
				return errFolderNotFound
			}
			var newParent int64
			if in.ParentID != nil {
				newParent = *in.ParentID
				if _, ok := parents[newParent]; !ok {
					return errFolderNotFound
				}
				if WouldCycle(parents, id, newParent) {
					return uerr(400, "Klasör kendi içine veya alt klasörüne taşınamaz")
				}
			}
			if _, err := tx.ExecContext(ctx, workspace.Rebind("UPDATE kokpit_note_folders SET name = ?, parent_id = ? WHERE id = ? AND owner = ?", pg), name, nullInt(in.ParentID), id, a.User); err != nil {
				return err
			}
			f, err = s.folder(ctx, tx, pg, a.User, id)
			return err
		})
	})
	return f, err
}

// DeleteFolder klasörü siler: içindeki notlar klasörsüz kalır, alt klasörler
// silinen klasörün üstüne taşınır.
func (s *Service) DeleteFolder(ctx context.Context, a Actor, id int64) error {
	if !a.canWrite() {
		return errReadOnly
	}
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		return withTx(ctx, db, func(tx *sql.Tx) error {
			f, err := s.folder(ctx, tx, pg, a.User, id)
			if err != nil {
				return err
			}
			stmts := []struct {
				q    string
				args []any
			}{
				{"UPDATE kokpit_note_folders SET parent_id = ? WHERE parent_id = ? AND owner = ?", []any{nullInt(f.ParentID), id, a.User}},
				{"UPDATE kokpit_notes SET folder_id = NULL WHERE folder_id = ? AND owner = ?", []any{id, a.User}},
				{"DELETE FROM kokpit_note_folders WHERE id = ? AND owner = ?", []any{id, a.User}},
			}
			for _, st := range stmts {
				if _, err := tx.ExecContext(ctx, workspace.Rebind(st.q, pg), st.args...); err != nil {
					return err
				}
			}
			return nil
		})
	})
}
