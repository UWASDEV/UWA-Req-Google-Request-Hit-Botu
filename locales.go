package main

import "strings"

// locales.go — UI "Lokasyon" secimi -> dil kimligi. Accept-Language (Request + Browser, tel),
// browser VM egress'i ve navigator.language/languages TEK BU KAYNAKTAN turer; proxy ulkesi
// arayuz tarafinda AYNI ISO kodundan turer.
//
// Accept-Language kurallari:
//	en-US -> "en-US,en;q=0.9"                       (Ingilizce-birincil: legacy kuyruk YOK)
//	en-GB -> "en-GB,en;q=0.9"                       (ayni kural)
//	de-DE -> "de-DE,de;q=0.9,en-US;q=0.8,en;q=0.7"  (Ingilizce-olmayan: legacy kuyruk VAR)

// webLocale — bir lokasyonun dil kimligi.
type webLocale struct {
	Code    string   // ISO-3166 alpha-2 kucuk harf (proxy country-XX ile AYNI kod)
	Primary string   // BCP-47 birincil etiket, orn "tr-TR"
	Extra   []string // Chrome'un o dil icin EK listeledigi etiket(ler); yalniz Norvec ("no")

	// TZ — IANA saat dilimi. Browser modu VM'inin Date/Intl dilimi BURADAN gelir.
	// Cikis IP'sinin cografyasiyla TUTARLI olmali: sabit bir dilim iddia edip baska ulkeden
	// cikmak bedava bir tutarsizlik tell'idir. Coklu-dilimli ulkelerde (us/ca/au) EN KALABALIK
	// bolge secildi; profil basina rastgele secim ayni oturumda dilim oynamasina yol acardi.
	TZ string
}

// defaultLocation — lokasyon secilmemis/taninmamissa kullanilan kod.
const defaultLocation = "tr"

// webLocales — Turkiye (varsayilan) + Tier 1 (Malezya dahil). Kod kumesi arayuzdeki
// lokasyon listesiyle AYNI olmak ZORUNDA.
var webLocales = map[string]webLocale{
	"tr": {"tr", "tr-TR", nil, "Europe/Istanbul"},
	"us": {"us", "en-US", nil, "America/New_York"},
	"de": {"de", "de-DE", nil, "Europe/Berlin"},
	"au": {"au", "en-AU", nil, "Australia/Sydney"},
	"at": {"at", "de-AT", nil, "Europe/Vienna"},
	"be": {"be", "nl-BE", nil, "Europe/Brussels"},
	"gb": {"gb", "en-GB", nil, "Europe/London"},
	"dk": {"dk", "da-DK", nil, "Europe/Copenhagen"},
	"fi": {"fi", "fi-FI", nil, "Europe/Helsinki"},
	"fr": {"fr", "fr-FR", nil, "Europe/Paris"},
	"kr": {"kr", "ko-KR", nil, "Asia/Seoul"},
	"nl": {"nl", "nl-NL", nil, "Europe/Amsterdam"},
	"ie": {"ie", "en-IE", nil, "Europe/Dublin"},
	"es": {"es", "es-ES", nil, "Europe/Madrid"},
	"se": {"se", "sv-SE", nil, "Europe/Stockholm"},
	"ch": {"ch", "de-CH", nil, "Europe/Zurich"},
	"it": {"it", "it-IT", nil, "Europe/Rome"},
	"jp": {"jp", "ja-JP", nil, "Asia/Tokyo"},
	"ca": {"ca", "en-CA", nil, "America/Toronto"},
	"my": {"my", "ms-MY", nil, "Asia/Kuala_Lumpur"},
	"no": {"no", "nb-NO", []string{"no"}, "Europe/Oslo"},
	"nz": {"nz", "en-NZ", nil, "Pacific/Auckland"},
}

// localeFor — kod -> lokal. Bos/taninmaz/bozuk kod DAIMA Turkiye'ye (varsayilan) duser.
func localeFor(code string) webLocale {
	if l, ok := webLocales[strings.ToLower(strings.TrimSpace(code))]; ok {
		return l
	}
	return webLocales[defaultLocation]
}

// activeLocale — cfg.Location'in cozulmus hali. cfg yalnizca main()'de, worker dongusunden
// ONCE yazilir ve sonra hic yazilmaz -> yaris yok.
//
// Bilerek memoize EDILMEDI: paket-init'te onbellege almak imkansiz (cfg henuz parse edilmemis).
// Tahsis maliyeti onemsiz.
func activeLocale() webLocale { return localeFor(cfg.Location) }

// baseTag — "tr-TR" -> "tr"; bolgesiz etiket kendisidir.
func baseTag(tag string) string {
	if i := strings.IndexByte(tag, '-'); i > 0 {
		return tag[:i]
	}
	return tag
}

// languageChain — Accept-Language ve navigator.languages'in ORTAK kaynagi.
func (l webLocale) languageChain() []string {
	base := baseTag(l.Primary)
	raw := []string{l.Primary}
	if base != "" && base != l.Primary {
		raw = append(raw, base)
	}
	raw = append(raw, l.Extra...)
	// Legacy Ingilizce kuyrugu YALNIZ Ingilizce-olmayan lokallere. Ingilizce-birincil lokalde
	// (en-US/en-GB/en-AU/...) "en-US,en" legacy DEGIL, dilin kendisidir; eklemek ayni dili iki
	// kez listelemek olurdu.
	if base != "en" {
		raw = append(raw, "en-US", "en")
	}
	// Dedupe: bugunku tabloda HIC atesleme yok (hicbir satir tekrar uretmiyor). Ileride bir satir
	// Extra:["en"] gibi bir sey eklerse cift etiketi yapisal olarak engeller — gercek Chrome ayni
	// etiketi iki kez listelemez, listelersek tell olur.
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// acceptLanguage — q-chain: ilk etiket q'suz, sonrakiler 0.9'dan 0.1 azalarak.
func (l webLocale) acceptLanguage() string {
	c := l.languageChain()
	var b strings.Builder
	for i, t := range c {
		if i > 9 { // tablo defekt guard'i: gecerli tabloda zincir <= 5 (Norvec). Asla calismaz.
			break
		}
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(t)
		if i > 0 {
			b.WriteString(";q=0.")
			b.WriteByte(byte('0' + 10 - i)) // i=1 -> '9', i=2 -> '8', ...
		}
	}
	return b.String()
}

// navLanguage / navLanguages — Browser modu VM navigator degerleri; Accept-Language ile AYNI
// zincirden turer (tel, VM egress'i ve VM kimligi ayni gercegi soyler).
func (l webLocale) navLanguage() string    { return l.languageChain()[0] }
func (l webLocale) navLanguages() []string { return l.languageChain() }
