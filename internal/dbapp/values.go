package dbapp

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Bin ikili değerin istemciye giden özeti.
type Bin struct {
	B64  string `json:"$bin"`
	Size int    `json:"size"`
}

// Column sonuç sütunu.
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

const binPreview = 64

// Encode veritabanı değerini sözleşmedeki biçime çevirir: nil, string veya Bin.
// full=true ise ikili değerin tamamı base64 olarak verilir (dışa aktarma için).
func Encode(v any, dbType string, full bool) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		n := len(x)
		b := x
		if !full && n > binPreview {
			b = x[:binPreview]
		}
		return Bin{B64: base64.StdEncoding.EncodeToString(b), Size: n}
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case uint64:
		return strconv.FormatUint(x, 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case time.Time:
		return formatTime(x, dbType)
	case fmt.Stringer:
		return x.String()
	}
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprint(v)
}

// formatTime zamanı veritabanının yazdığına yakın biçimde verir.
func formatTime(t time.Time, dbType string) string {
	ty := strings.ToUpper(dbType)
	switch {
	case ty == "DATE":
		return t.Format("2006-01-02")
	case strings.Contains(ty, "TZ") || strings.Contains(ty, "WITH TIME ZONE"):
		return t.Format("2006-01-02 15:04:05.999999Z07:00")
	case strings.HasPrefix(ty, "TIMESTAMP") || strings.HasPrefix(ty, "DATETIME"):
		return t.Format("2006-01-02 15:04:05.999999")
	}
	return t.Format(time.RFC3339Nano)
}

// scanRows en fazla max satır okur; truncated daha fazla satır olduğunu gösterir.
func scanRows(rows *sql.Rows, max int, full bool) ([]Column, [][]any, bool, error) {
	cts, err := rows.ColumnTypes()
	if err != nil {
		return nil, nil, false, err
	}
	cols := make([]Column, len(cts))
	for i, ct := range cts {
		cols[i] = Column{Name: ct.Name(), Type: strings.ToLower(ct.DatabaseTypeName())}
	}
	out := [][]any{}
	truncated := false
	vals := make([]any, len(cts))
	ptrs := make([]any, len(cts))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if len(out) >= max {
			truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return cols, out, truncated, err
		}
		row := make([]any, len(vals))
		for i, v := range vals {
			row[i] = Encode(v, cols[i].Type, full)
		}
		out = append(out, row)
	}
	if !truncated {
		if err := rows.Err(); err != nil {
			return cols, out, truncated, err
		}
	}
	return cols, out, truncated, nil
}

// argString istemciden gelen JSON değerini sorgu parametresine çevirir (nil = NULL).
func argString(raw json.RawMessage, pg bool) (any, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil, nil
	}
	switch s[0] {
	case '"':
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		return v, nil
	case 't', 'f':
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, err
		}
		if pg {
			return strconv.FormatBool(b), nil
		}
		if b {
			return "1", nil
		}
		return "0", nil
	case '{', '[':
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		// {"$bin": ...} biçimindeki ikili değer geri gönderilemez
		if m, ok := v.(map[string]any); ok {
			if _, isBin := m["$bin"]; isBin {
				return nil, fmt.Errorf("ikili değer düzenlenemez")
			}
		}
		b, _ := json.Marshal(v)
		return string(b), nil
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, err
	}
	return n.String(), nil
}
