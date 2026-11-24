package main

import (
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"strconv"
	"time"
)

// gtokens.go — Google SERP kimlik/impression token'lari. ved/ei SENTEZLENMEZ — served SERP
// HTML'den cikarilir (served-impression ile %100 tutarli). aqid ei'nin zaman-prefix'inden
// turer; zx gonderim ani; opi sabit build sabiti.

const googleOPI = "89978449" // sabit build sabiti (per-user DEGIL)

var (
	// ei kaynaklari: bootstrap kEI + organik sonuc h3 id.
	reKEI   = regexp.MustCompile(`kEI:'([A-Za-z0-9_-]{10,30})'`)
	reH3Ei  = regexp.MustCompile(`<h3[^>]*id="_([A-Za-z0-9_-]{10,30})_\d+"`)
	b64uNoP = base64.RawURLEncoding
)

// sessionTokens — bir SERP oturumunun token'lari.
type sessionTokens struct {
	ei             string
	aqid           string
	queryStartMs   int64
	queryStartSecs uint32
}

// extractEi — SERP HTML'den ei (kEI bootstrap oncelikli; h3 id fallback). "" = yok.
func extractEi(html string) string {
	if m := reKEI.FindStringSubmatch(html); len(m) >= 2 {
		return m[1]
	}
	if m := reH3Ei.FindStringSubmatch(html); len(m) >= 2 {
		return m[1]
	}
	return ""
}

// decodeEiSeconds — ei'nin ilk 4 baytindaki UInt32LE timestamp (saniye) veya 0.
// Makul pencere (2023..2035) disi -> 0 (bozuk/degisik format).
func decodeEiSeconds(ei string) uint32 {
	b, err := b64uNoP.DecodeString(ei)
	if err != nil || len(b) < 4 {
		return 0
	}
	s := binary.LittleEndian.Uint32(b[0:4])
	if s < 1672531200 || s > 2051222400 {
		return 0
	}
	return s
}

// buildTimePrefixedId — 17 bayt: UInt32LE(seconds) + 13 random, Base64Url (23 char,
// padding'siz) — ei/aqid sekli. aqid uretimi icin (ei HTML'den geldiginden aqid
// ayni saniye-prefix + farkli tail).
func buildTimePrefixedId(seconds uint32, r *simRng) string {
	buf := make([]byte, 17)
	binary.LittleEndian.PutUint32(buf[0:4], seconds)
	copy(buf[4:], r.bytes(13))
	return b64uNoP.EncodeToString(buf)
}

// mintTokens — served SERP HTML'den token'lari kur. ei extract edilir; oturum saati
// ei'nin gomulu timestamp'inden (tum beacon'lar served-tutarli). ei yoksa/decode
// edilemezse ei="" doner -> cagiran beacon'lari ATLAR (ei-siz me=↔zx tutarsizligi
// riski; graceful degrade -> yalniz ping).
func mintTokens(html string, r *simRng) sessionTokens {
	ei := extractEi(html)
	if ei == "" {
		return sessionTokens{} // ei yok -> beacon atlanir
	}
	secs := decodeEiSeconds(ei)
	nowMs := time.Now().UnixMilli()
	if secs == 0 {
		// ei var ama timestamp decode edilemedi -> saati now'dan al (aqid yine ei-bagli degil).
		secs = uint32(nowMs / 1000)
	}
	return sessionTokens{
		ei:             ei,
		aqid:           buildTimePrefixedId(secs, r),
		queryStartMs:   int64(secs) * 1000,
		queryStartSecs: secs,
	}
}

// freshZx — cache-buster: gonderim ani ms (Chrome her gen_204'e taze zx damgalar).
func freshZx() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}
