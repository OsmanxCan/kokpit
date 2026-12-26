package gallery

// Okunabilir dosya kümesi (SQL). Dosyalarım'ın erişim kuralıyla aynıdır:
//   - kendi dosyaları,
//   - kendisiyle paylaşılan öğeler ve paylaşılan klasörlerin içindeki her şey (özyinelemeli),
//   - (isteğe bağlı) kendisiyle paylaşılan albümlerdeki, albüm sahibine ait öğeler.
// Silinmiş (çöp kutusundaki) öğeler hiçbir zaman dahil edilmez.

// Kaynak seçenekleri.
const (
	SourceMine   = "mine"
	SourceShared = "shared"
	SourceAll    = "all"
)

// NormSource bilinmeyen değerleri "all" yapar.
func NormSource(s string) string {
	switch s {
	case SourceMine, SourceShared:
		return s
	}
	return SourceAll
}

// sharedCTE kullanıcıyla paylaşılan ağaçlardaki dosya kimlikleri (sh).
const sharedCTE = `WITH RECURSIVE sh (id) AS (
	SELECT f0.id FROM kokpit_file_shares s0 JOIN kokpit_files f0 ON f0.id = s0.file_id
	WHERE s0.username = ? AND f0.owner <> ? AND f0.deleted_at IS NULL
	UNION
	SELECT c.id FROM kokpit_files c JOIN sh ON c.parent_id = sh.id WHERE c.deleted_at IS NULL
) `

// albumCond kullanıcıyla paylaşılan albümlerdeki öğeler (f takma adına göre).
const albumCond = `f.id IN (SELECT ai.file_id FROM kokpit_album_items ai
	JOIN kokpit_album_shares asx ON asx.album_id = ai.album_id
	JOIN kokpit_albums al ON al.id = ai.album_id
	WHERE asx.username = ? AND al.owner = f.owner)`

// Scope kokpit_files f üzerinde okunabilirlik koşulu üretir. cte sorgunun en başına
// (cteArgs ile), cond WHERE içine (condArgs ile) yazılır. cond silinmiş öğeleri dışlar.
func Scope(user, source string, withAlbums bool) (cte string, cteArgs []any, cond string, condArgs []any) {
	source = NormSource(source)
	var parts []string
	if source != SourceShared {
		parts = append(parts, "f.owner = ?")
		condArgs = append(condArgs, user)
	}
	if source != SourceMine {
		cte, cteArgs = sharedCTE, []any{user, user}
		parts = append(parts, "f.id IN (SELECT id FROM sh)")
		if withAlbums {
			parts = append(parts, albumCond)
			condArgs = append(condArgs, user)
		}
	}
	cond = "f.deleted_at IS NULL AND ("
	for i, p := range parts {
		if i > 0 {
			cond += " OR "
		}
		cond += p
	}
	cond += ")"
	return cte, cteArgs, cond, condArgs
}
