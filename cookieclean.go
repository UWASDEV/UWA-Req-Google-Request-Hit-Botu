package main

// cookieclean.go — "clean-expired-cookies" TEK-ATIS bakim komutu (otomasyondan BAGIMSIZ).
//
// KURAL: Cerez import dizinindeki bir dosya, icinde GELECEK-TARIHLI (suresi ilerideki) bir
// Google-Search cerezi (google.<public-suffix>: google.com, google.com.tr, google.de… ;
// youtube vb. HARIC) YOKSA silinir. SESSION (suresiz, exp<=0) cerez KURTARMAZ (GMAIL_AT gibi
// kalintilar auth'u olu dosyayi tutmasin). Bos/bozuk/cerez-olmayan/hepsi-expired/yalniz-session
// dahil silinir. TEK FAIL-SAFE: okuma HATASI (gecici AV/IO kilidi) -> KORU.
//
// Motorun kendi cerez mantigini yeniden kullanir (parseAnyCookieEntries + expiry hesabi).
// Gonderme-yolu (parseCookieFileErr: registrableDomain == google.com) DEGISMEZ; bu komut AYRI
// bir "olu dosya mi" sorusu sorar (kapsam bilincli genis).

import (
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// isGoogleSearchHost — host bir Google-Search alani mi? google.<public-suffix>: eTLD'nin onundeki
// TEK etiket "google" olmali. google.com / google.com.tr / google.de / accounts.google.com -> true;
// youtube.com / notgoogle.com / bos / public-suffix'in kendisi -> false. Panik uretmez (tum
// hata/bos yollar guard'li).
func isGoogleSearchHost(domain string) bool {
	host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if host == "" {
		return false
	}
	reg, err := publicsuffix.EffectiveTLDPlusOne(host) // "google.com.tr" / "youtube.com"
	if err != nil {
		return false // host'un kendisi public suffix / eTLD+1 yok
	}
	suffix, _ := publicsuffix.PublicSuffix(host) // "com.tr" / "com"
	if suffix == "" {
		return false
	}
	return strings.TrimSuffix(reg, "."+suffix) == "google" // reg = <label>.<suffix>
}

// fileHasLiveGoogleSearchCookie — dosya baytlarinda GELECEK-TARIHLI >=1 Google-Search cerezi var mi?
// "canli" = isGoogleSearchHost(domain) && ad bos degil && exp>now (GELECEK). session (exp<=0) ve
// expired (exp<=now) SAYILMAZ. expiry hesabi yukleyiciyle birebir: ExpirationDate
// once, expires fallback, ms-epoch (>1e12)->sn.
func fileHasLiveGoogleSearchCookie(data []byte, now int64) bool {
	for _, e := range parseAnyCookieEntries(data) {
		if strings.TrimSpace(e.Name) == "" || !isGoogleSearchHost(e.Domain) {
			continue
		}
		exp := e.ExpirationDate
		if exp == 0 {
			exp = e.Expires
		}
		if exp > 1e12 { // ms epoch -> saniye
			exp /= 1000
		}
		if int64(exp) > now { // YALNIZ gelecek-tarihli -> CANLI (session exp<=0 / past -> DEGIL)
			return true
		}
	}
	return false
}

// cleanResult — tek-atis temizligin sayaclari (NDJSON cikti; lowercase wire tag'leri).
type cleanResult struct {
	Scanned   int  `json:"scanned"`
	Deleted   int  `json:"deleted"` // dryRun'da "silinecek" sayisi
	Kept      int  `json:"kept"`    // canli Google-Search cerezi VAR -> korundu
	ReadErr   int  `json:"readErr"` // okuma hatasi -> fail-safe KORU
	DeleteErr int  `json:"deleteErr"`
	DryRun    bool `json:"dryRun"`
}

// emitCleanResult / emitCleanProgress — res DEGERLE gecilir (adres kopyanin -> her emit BAGIMSIZ
// anlik goruntu; logger goroutine'i json.Marshal ederken cagiranin res'i degismeye devam etse de
// yaris YOK). ⚠ *cleanResult'a cevirme / cagiranin res'ini closure'la yakalama: logger'la yaris uretir.
func emitCleanResult(res cleanResult)   { emit(LogMsg{Type: "cleanResult", Clean: &res}) }
func emitCleanProgress(res cleanResult) { emit(LogMsg{Type: "cleanProgress", Clean: &res}) }

// runCleanExpiredCookies — dizini tarar; yukaridaki KURAL. dryRun=true: removeFn HIC cagrilmaz,
// yalniz say. Sonuc HER cikista (normal VEYA panik) emit edilir; panik yanlis-silme URETMEZ,
// yalniz durur.
func runCleanExpiredCookies(dir string, dryRun bool) cleanResult {
	now := time.Now().Unix()
	res := cleanResult{DryRun: dryRun}
	defer func() {
		if r := recover(); r != nil { // beklenmeyen (ulasilamaz) panik: fail-safe, kismi sonucu bildir
			emit(LogMsg{Type: "error", Message: "Çerez temizliği beklenmeyen bir hatayla durdu."})
		}
		emitCleanResult(res)
	}()

	for _, p := range scanDir(dir) { // yalniz .json/.txt; alt dizin (used/dead) taranmaz
		res.Scanned++
		if res.Scanned%5000 == 0 {
			emitCleanProgress(res) // seyrek ilerleme (dryRun dahil)
		}
		data, err := cookieReadFileFn(p)
		if err != nil { // OKUMA HATASI (gecici) -> TEK fail-safe: KORU
			res.ReadErr++
			continue
		}
		if fileHasLiveGoogleSearchCookie(data, now) { // canli Google-Search cerezi VAR -> KORU
			res.Kept++
			continue
		}
		if dryRun {
			res.Deleted++ // "silinecek" (removeFn CAGRILMAZ)
			continue
		}
		if removeFn(p) != nil {
			res.DeleteErr++ // silme hatasi -> dosya kaldi
			continue
		}
		res.Deleted++
	}
	return res
}
