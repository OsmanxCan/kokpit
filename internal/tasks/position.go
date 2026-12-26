package tasks

// Görev sıraları kesirli sayılardır (DOUBLE): iki görevin arasına taşınan görev
// komşularının ortasını alır, böylece sadece taşınan satır güncellenir. Ara çok
// küçülürse (< minGap) sütundaki bütün görevler yeniden numaralanır.

const (
	posStep = 1024.0
	minGap  = 1e-6
)

// between iki komşu arasındaki sıra. lo = üstteki komşunun sırası (yoksa nil),
// hi = alttaki komşunun sırası (yoksa nil). ok=false: ara çok dar (veya sıra
// bozuk), sütun yeniden numaralanmalı.
func between(lo, hi *float64) (pos float64, ok bool) {
	switch {
	case lo == nil && hi == nil:
		return posStep, true
	case lo == nil:
		return *hi - posStep, true
	case hi == nil:
		return *lo + posStep, true
	}
	if *hi-*lo < minGap {
		return 0, false
	}
	p := *lo + (*hi-*lo)/2
	if p <= *lo || p >= *hi { // kayan nokta hassasiyeti bitti
		return 0, false
	}
	return p, true
}

// renumber sırayı 1024, 2048, … olarak yeniden dağıtır.
func renumber(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = posStep * float64(i+1)
	}
	return out
}

// insertAt id'yi listenin idx konumuna yerleştirir (idx sınırlara çekilir).
func insertAt(ids []int64, idx int, id int64) []int64 {
	if idx < 0 {
		idx = 0
	}
	if idx > len(ids) {
		idx = len(ids)
	}
	out := make([]int64, 0, len(ids)+1)
	out = append(out, ids[:idx]...)
	out = append(out, id)
	return append(out, ids[idx:]...)
}

// placement taşıma hedefinin hesaplanması: ids sütundaki görevler (taşınan hariç,
// sırayla), pos aynı sıradaki sıraları. beforeID taşınan görevin hemen üstünde,
// afterID hemen altında kalacak görev (0 = verilmedi). Dönen idx yeni konum;
// ok=false ise komşu bulunamadı.
func placement(ids []int64, beforeID, afterID int64) (idx int, ok bool) {
	find := func(id int64) int {
		for i, x := range ids {
			if x == id {
				return i
			}
		}
		return -1
	}
	switch {
	case beforeID != 0 && afterID != 0:
		b, a := find(beforeID), find(afterID)
		if b < 0 || a < 0 || a != b+1 {
			// komşular yan yana değil (liste eski olabilir): üstteki komşuya göre yerleştir
			if b >= 0 {
				return b + 1, true
			}
			if a >= 0 {
				return a, true
			}
			return 0, false
		}
		return a, true
	case beforeID != 0:
		b := find(beforeID)
		if b < 0 {
			return 0, false
		}
		return b + 1, true
	case afterID != 0:
		a := find(afterID)
		if a < 0 {
			return 0, false
		}
		return a, true
	}
	return len(ids), true
}

// positionAt idx konumuna yerleşecek görevin sırası (pos sıralı). ok=false: yeniden numaralanmalı.
func positionAt(pos []float64, idx int) (float64, bool) {
	var lo, hi *float64
	if idx > 0 {
		lo = &pos[idx-1]
	}
	if idx < len(pos) {
		hi = &pos[idx]
	}
	return between(lo, hi)
}
