package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"
)

// CookieEntry — JSON cookie dosyasi formati (Cookie-Editor / EditThisCookie export).
type CookieEntry struct {
	Name           string  `json:"name"`
	Value          string  `json:"value"`
	Domain         string  `json:"domain"`
	Path           string  `json:"path"`
	Secure         bool    `json:"secure"`
	HTTPOnly       bool    `json:"httpOnly"`
	SameSite       string  `json:"sameSite"`
	HostOnly       *bool   `json:"hostOnly"`       // Cookie-Editor: acik host-only; yoksa leading-dot'tan cikarilir
	ExpirationDate float64 `json:"expirationDate"` // Cookie-Editor/EditThisCookie (saniye)
	Expires        float64 `json:"expires"`        // Playwright/DevTools export (saniye)
}

type cookieJSONFile struct {
	Cookies []CookieEntry `json:"cookies"`
	// StorageState — SARMALI export formati: {version, storageState:{cookies,origins},
	// spoofingData, metadata} (Playwright). Cerezler ust-seviyede DEGIL, storageState icinde
	// gomulu; ust-seviye cookies bos olunca buraya dusulur.
	StorageState *struct {
		Cookies []CookieEntry `json:"cookies"`
	} `json:"storageState"`
}

// preparedCookie — parse-aninda hazirlanmis (sanitize + host-only cozulmus + expiry-set) tek
// cerez + jar'a beslenecegi setHost. Her oturum icin TAZE jar bundan kurulur (per-session).
type preparedCookie struct {
	c       *http.Cookie
	setHost string
}

// parsedCookieSlot — bir cookie dosyasinin hazir cerezleri. Her worker turu (oturum) icin
// bunlardan TAZE bir gercek-tarayici jar'i kurulur (newSessionJar): oturum-ici Set-Cookie ile
// guncellenir (STRP rotasyonu), turlar-arasi birikmez, eszamanli worker'lar izole. Yalniz
// hedef-sitenin kayitli-alanina (google.com eTLD+1) ait cerezler tutulur. jar RFC 6265 §5.1.3
// domain-match + §5.4 sira + CANLI expiry uygular; expired SetCookies-aninda reddedilir.
// tough-cookie+tldts karsiligi: net/http/cookiejar + publicsuffix.
type parsedCookieSlot struct {
	cookies []preparedCookie
	// path — cerezlerin OKUNDUGU kaynak dosya (kanonik: filepath.Abs+Clean).
	path string
}

var (
	// cookieReadFileFn — TEST DIKISI. parseCookieFileErr okumayi bunun uzerinden yapar (okuma
	// hatasi/panik enjeksiyonu test edilebilsin).
	cookieReadFileFn = os.ReadFile
	// removeFn — TEST DIKISI (silme hatasini test etmek icin). cookieclean.go
	// (runCleanExpiredCookies) kullanir.
	removeFn = os.Remove
)

// canonicalCookiePath — bir cookie yolunun tek kanonik stringi (Clean(Abs)). scanDirErr /
// cookieDirPaths / parseCookieFileErr bununla yazar/karsilastirir.
func canonicalCookiePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

// errCookieEmpty / errCookieNoTarget — KALICI ayristirma hatalari. Sinif SART: "yeniden dene"
// ile "bu dosyayi bir daha acma" arasindaki farki tasiyan tek bilgi bu.
var (
	errCookieEmpty    = errors.New("cerez dosyasi bos ya da ayristirilamaz")
	errCookieNoTarget = errors.New("hedef siteye gonderilecek cerez yok")
)

// errCookieExhausted — newSession'in tukenme dali (cookieexhaust.go / session.go). BURADA
// tanimli cunku session.go `errors` import ETMIYOR.
var errCookieExhausted = errors.New("cerez dizininde kullanilabilir cerez kalmadi")

// buildJar — hazir cerezlerden gercek-tarayici jar'i. TEMBEL YOL YOKTUR ve olmamalidir:
// parseCookieFileErr kendi ciktisini dogrulamak icin bunu cagiriyor, tembel newSessionJar
// cagirsaydi ayristirma kendini yeniden cagirir ve YIGIN TASMASI olurdu.
func buildJar(cs []preparedCookie) http.CookieJar {
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return nil
	}
	for _, pc := range cs {
		jar.SetCookies(&url.URL{Scheme: "https", Host: pc.setHost, Path: "/"}, []*http.Cookie{pc.c})
	}
	return jar
}

// newSessionJar — slot'un hazir cerezlerinden TAZE gercek-tarayici jar'i (per-session).
// SetCookies expired'i reddeder (canli expiry) + public-suffix guard.
//
// slot == nil -> nil: pickCookieSlot ayristirilamayan dosyada nil doner (cerezsiz tur). nil jar
// `ingestSetCookies`'i kisa devre yaptirir (session.go), yani cerezsiz tur SERP'ten Set-Cookie
// kabul edip tiklama/ping'de geri YOLLAMAZ — tel davranisi budur.
//
// Slot seciminde TAZE ayristiriliyor (pickCookieSlot -> parseCookieFileErr). `slot.cookies`
// mutlaka doludur: parseCookieFileErr bos `cookies` DONDURMEZ (errCookieNoTarget).
func newSessionJar(slot *parsedCookieSlot) http.CookieJar {
	if slot == nil {
		return nil
	}
	return buildJar(slot.cookies)
}

// cookieHeaderFromJar — jar'dan verilen URL icin "name=v; name=v" Cookie header'i (RFC 6265
// §5.1.3 domain+path match + §5.4 sira + canli expiry). Prod bunu Session.cookieHeaderFor ile
// her istegin URL'ine gore cagirir (per-path).
func cookieHeaderFromJar(jar http.CookieJar, u *url.URL) string {
	if jar == nil || u == nil {
		return ""
	}
	cs := jar.Cookies(u)
	if len(cs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, c := range cs {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(c.Name)
		b.WriteByte('=')
		b.WriteString(c.Value)
	}
	return b.String()
}

// googleTargetURL — botun TEK cerez-hedefi: buildSearchURL + TUM beacon/ping/click www.google.com.
// Kok path: Path=/ cerezleri her istek-path'ine (/search, /gen_204, /url) eslesir (Google auth
// cerezleri Path=/). Nadir path-scoped cerez kok-header'dan duser = guvenli, over-send yok.
var googleTargetURL = &url.URL{Scheme: "https", Host: "www.google.com", Path: "/"}

// googleTargetReg — hedefin kayitli-alani (eTLD+1) = "google.com" (PSL). parseCookieFile
// pre-filter'i buna gore: yalniz google.com ailesi cerezler jar'a beslenir (kaba
// Contains("google") yerine PSL — gercek tarayici da yalniz ziyaret edilen sitenin cerezlerini tutar).
var googleTargetReg = registrableDomain("www.google.com")

// registrableDomain — host'un kayitli-alani/eTLD+1 (PSL). Hata (public suffix vb.) -> host aynen
// (pre-filter hedef-reg'e esit olmadigi icin eler).
func registrableDomain(host string) string {
	if reg, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return reg
	}
	return host
}

// ÇEREZ SEÇİMİ — DURUMSUZ. Kural tek cumle: DIZINDEKI TUM CEREZLER KULLANILIR — on kontrol
// yok, slot kontrolu yok, kesif yok.

// scanDirErr — taramanin HATA TASIYAN bicimi.
//
// ⚠ "GIRDI YOK" ILE "OKUYAMADIM" AYRI SEYLERDIR ve ayrimi KAPSAYICI belirler:
//   - bos yol                                        -> BOS SONUC, hata DEGIL (yapilandirilmamis)
//   - girdi ENOENT ama KAPSAYICI dizin okunabiliyor  -> BOS SONUC, hata DEGIL (gercek bosluk)
//   - girdi ENOENT ve KAPSAYICI da okunamiyor        -> BASARISIZ (mount/AV/surucu olayi)
//   - izin/IO/ag hatasi                              -> BASARISIZ
//
// KAPSAYICI KURALI SART: `cfg.CookieFile` bir DOSYA da olabilir (asagidaki !IsDir dali). O tek
// dosya tuketilip silindiginde (refreshCookieFile -> removeFn) os.Stat ENOENT verir; "ENOENT
// daima basarisizlik" deseydik tarama-durumu SONSUZA DEK false kalir, tukenme mandali HIC
// kurulmaz ve otomasyon SURESIZ cerezsiz kosardi. Kapsayici kurali iki vakayi ayiriyor:
// dosya silindi ama klasoru duruyor => BOSLUK (mandal kurulur); klasor de okunamiyor => KARAR YOK.
func scanDirErr(p string) ([]string, error) {
	if strings.TrimSpace(p) == "" {
		return nil, nil
	}
	info, err := os.Stat(p)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if _, perr := os.Stat(filepath.Dir(canonicalCookiePath(p))); perr != nil {
			return nil, err // KAPSAYICI da yok -> KARAR VERME
		}
		return nil, nil // gercek BOSLUK
	}
	if !info.IsDir() {
		return []string{p}, nil
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".txt") {
			out = append(out, filepath.Join(p, e.Name()))
		}
	}
	return out, nil
}

// scanDir — verilen yol bir klasor ise icindeki .json/.txt dosyalarini doner, dosya ise tek elemanli liste.
//
// scanDirErr'i DOGRUDAN cagirir, `scanDirFn` dikisini BILEREK atlar (dikis yalniz
// cookieDirPaths'in taramalarini saymali; bkz. scanDirFn yorumu).
func scanDir(p string) []string {
	paths, _ := scanDirErr(p)
	return paths
}

// cookiePathsFn — TEST DIKISI. Canli harness'ler havuzu BURADAN enjekte eder.
var cookiePathsFn = cookieDirPaths

// cookiePathsWithStatus — havuz + TARAMA DURUMU.
//
// `cookiePathsFn` dikisini SARMALAR, yerine GECMEZ: `useCookiePaths` uzerinden havuzu enjekte
// eden cagri yerleri aynen calisir. O harness'lar gercek taramaya HIC girmedigi icin
// `cookieScanFailed` sifir degerinde (false) kalir -> scanOK true.
//
// ⚠ DEGERLENDIRME SIRASI NORMATIF: cookiePathsFn() ONCE cagrilir, cookieScanFailed SONRA
// okunur — bayrak taramanin KENDISI tarafindan guncelleniyor. Go'nun soldan-saga kurali bunu
// bu yaziliste garanti eder, ama "ok := !cookieScanFailed.Load(); return cookiePathsFn(), ok"
// bicimindeki dogal bir refaktor scanOK'u BIR CAGRI GERIYE kaydirir (bir tur gecikmeli karar).
func cookiePathsWithStatus() ([]string, bool) {
	return cookiePathsFn(), !cookieScanFailed.Load()
}

// scanDirFn — ENJEKSIYON DIKISI (test icin).
//
// Bazi cagri yerleri bu dikisi BILEREK ATLAR: `main.go`'nun acilistaki "Cerezler: %d dosya
// bulundu" satiri (TEK uretim yeri) bunlardan biri. Sayac YALNIZ cookieDirPaths'in
// taramalarini saymali.
// (TIPI `func(string) ([]string, error)` — hata tasiyan bicim; `scanDir` bu dikisi ATLAR.)
var scanDirFn = scanDirErr

var (
	cookieDirMu    sync.Mutex
	cookieDirCache []string
	cookieDirValid bool // AYRI BAYRAK: nil dilim GECERLI bir sonuctur (bos dizin)
	cookieDirAt    time.Time

	// cookieScanFailed — SON GERCEK taramanin durumu. SIFIR DEGERI false = "bilinen bir
	// basarisizlik yok"; harness'lar (useCookiePaths) gercek taramaya girmedigi icin bu
	// dogru varsayilan. Onbellek isabetlerinde GUNCELLENMEZ, yani uretimde cookieDirTTL
	// kadar (2 sn) BAYAT olabilir — mandal karari bu yuzden tek basina buna dayanmiyor,
	// confirmAndNoteExhausted'in ZORUNLU taze taramasi kendi kontrolunu yeniden yapiyor.
	cookieScanFailed atomic.Bool
)

// cookieDirTTL — dizin aynasinin tazeleme araligi. Kosum sirasinda yeni cerez eklenebilir;
// `dropCookiePath` yalniz BIZIM sildiklerimizi kapatir, eklenenleri degil.
const cookieDirTTL = 2 * time.Second

// cookieDirPaths — dizin aynasi. KOPYA doner: paylasilan dilimi vermek, cagiranin yerinde
// filtresinin ([:0] kalibi) onbellegi bozmasina yol acardi. Kopya 20k yolda ~320 KB / ~40 us,
// yerine gectigi taramanin (~19 ms) ~500'de biri.
func cookieDirPaths() []string {
	cookieDirMu.Lock()
	defer cookieDirMu.Unlock()
	if !cookieDirValid || time.Since(cookieDirAt) >= cookieDirTTL {
		paths, err := scanDirFn(cfg.CookieFile)
		cookieScanFailed.Store(err != nil)
		if err != nil {
			// ONCEKI AYNAYI KORU: gecici dizin hatasi (AV kilidi, ag surucusu, mount olayi)
			// havuzu SILMEZ — yalniz KARAR VERMEYI engeller. Zaman damgasi guncellenir ki
			// gecerli bir ayna varken her cagri yeniden taramasin.
			cookieDirAt = time.Now()
			return append([]string(nil), cookieDirCache...)
		}
		cookieDirCache = paths
		// KANONIKLESTIRME BURADA ve BIR KEZ. `scanDir` `filepath.Join` uretiyor — CLEAN ama
		// MUTLAK DEGIL; `parseCookieFileErr` ise `slot.path`'i `canonicalCookiePath`
		// (= Clean(Abs(p))) ile yaziyor. Ikisi GORELI bir `cfg.CookieFile` altinda FARKLI
		// dizelerdir ve `dropCookiePath` SESSIZ NO-OP olurdu.
		// SIMETRI SART: canonicalCookiePath Abs basarisiz olursa Clean'e duser ve tek
		// basarisizlik yolu os.Getwd() — surec geneli, yani iki taraf BIRLIKTE duser/basarir.
		for i := range cookieDirCache {
			cookieDirCache[i] = canonicalCookiePath(cookieDirCache[i])
		}
		cookieDirValid = true
		cookieDirAt = time.Now()
	}
	return append([]string(nil), cookieDirCache...)
}

// dropCookiePath — DIZINI BIZ DEGISTIRDIK: bir dosyayi sildi, aynasindan da cikar.
// TAM GECERSIZLEME DEGIL: geçersizleme her HIT'te bir yeniden tarama demekti ve tarama hizi
// 1/TTL degil ~HIT/s olurdu. Tek girdi cikarmak O(n) karsilastirma, taramanin ~190'da biri.
//
// KILIT SIRASI NORMATIF: cagirani (refreshCookieFile) `cookiePathMutex(path)` TUTUYOR, yani
// sira `cookiePathMutex -> cookieDirMu`, tek yonlu. `cookieDirMu` tutulurken ASLA cagrilmaz.
func dropCookiePath(p string) {
	cookieDirMu.Lock()
	for i, q := range cookieDirCache {
		if q == p {
			cookieDirCache = append(cookieDirCache[:i], cookieDirCache[i+1:]...)
			break
		}
	}
	cookieDirMu.Unlock()
	// Bozuk kayit da duser. CAGRI cookieDirMu BIRAKILDIKTAN SONRA: boylece tam zincir
	// cookiePathMutex -> cookieDirMu -> cookieBrokenMu tek yonlu kalir ve cookieBrokenMu
	// gercekten YAPRAK olur.
	forgetCookieBroken(p)
}

// resetCookieDirCache — AYNAYI SIFIRLA. TESTLER ICIN ZORUNLU.
//
// `cfg.CookieFile`'i geri yuklemek YETMEZ: ayna TTL boyunca yasar ve bir sonraki test
// ONCEKININ dizinini okurdu.
func resetCookieDirCache() {
	cookieDirMu.Lock()
	cookieDirCache, cookieDirValid, cookieDirAt = nil, false, time.Time{}
	cookieDirMu.Unlock()
}

// invalidateCookieDirMirror — YALNIZ dizin aynasini bayatlatir; bir sonraki cookieDirPaths
// TTL'e bakmadan yeniden tarar. URETIM primitifi (confirmAndNoteExhausted kullaniyor).
//
// resetCookieDirCache'ten AYRI OLMASI SART: o test-only sifirlama hattina bagli ve bozuk
// kumeyi + everSeen'i temizliyor. Dogrulayici tarama onu kullansaydi az once kurulan bozuk
// kumeyi SILER ve mekanizma KENDI KENDINI IPTAL EDERDI. Bu fonksiyon onbellegi de KORUR:
// yalniz gecerlilik bayragini dusurur.
func invalidateCookieDirMirror() {
	cookieDirMu.Lock()
	cookieDirValid = false
	cookieDirMu.Unlock()
}

// pickRandIntn — ENJEKSIYON DIKISI (secimi deterministik test etmek icin).
var pickRandIntn = rand.Intn

// pickCookieSlot — DIZINDEN bir cerez dosyasi. Secim durumsuz (kira/emeklilik/kesif/kalite
// YOK); tek durum, TUKENMEYI tespit etmek icin tutulan bozuk kumesidir (cookieexhaust.go).
func pickCookieSlot() *parsedCookieSlot {
	paths, scanOK := cookiePathsWithStatus()
	if len(paths) == 0 {
		// (A) DALI. scanOK false ise (dizin okunamadi) KARAR YOK. everSeen false ise
		// BILINCLI cerezsiz kosumdur.
		if scanOK && cookiePoolEverSeen.Load() {
			confirmAndNoteExhausted("hic cerez dosyasi kalmadi")
		}
		return nil // cerezsiz tur. GUARD ZORUNLU: rand.Intn(0) PANIK eder.
	}
	cookiePoolEverSeen.Store(true)

	start := pickRandIntn(len(paths)) // rastgele BASLANGIC: secim disiplini korunur
	slot, allCovered := sweepPool(paths, start)
	if slot != nil {
		return slot
	}
	if scanOK && allCovered {
		// (B) DALI. (scanOK konjunkti BILINCLI FAZLALIK: confirmAndNoteExhausted kendi
		// !scanOK kontrolunu yapiyor.)
		confirmAndNoteExhausted("kalan cerez dosyalarinin tamami bozuk")
	}
	return nil // cerezsiz tur
}

// sweepPool — DETERMINISTIK + BUTCELI supurme. Ikinci donus: "her yol ORTULDU ve hicbiri
// GECICI sebeple atlanmadi" = TUKENME ADAYI. Iki kosul BIRLIKTE saglanmadan true olmaz.
//
// BUTCE OKUMAYA UYGULANIR, ZIYARETE DEGIL: bilinen-bozuk yol bir harita aramasi (~100 ns),
// okuma ise ~1,1 ms. 103.680'lik bir havuzda ziyaretlerin tamami ~10 ms; butce (512) ise
// cagri basina ~0,56 sn okuma demek. Bozuk kume KALICI ve PAYLASILAN oldugu icin sinir her
// cagride en az min(butce, kalan-bilinmeyen) kadar ilerler.
func sweepPool(paths []string, start int) (*parsedCookieSlot, bool) {
	reads, unread, skipped := 0, 0, 0
	for i := 0; i < len(paths); i++ {
		if stopFlag.Load() {
			return nil, false // UI STOP'u ya da baska worker mandalladi
		}
		p := paths[(start+i)%len(paths)]
		if cookieBrokenHas(p) {
			continue // KALICI bozuk: OKUMA YOK, allCovered'i BLOKLAMAZ (ortulu)
		}
		if reads >= cookieSweepBudget {
			unread++ // butce bitti: bu yol icin KARAR VERILEMEZ
			continue
		}
		reads++
		slot, err := parseCookieFileErr(p)
		if err == nil {
			// CLAIM YOK: ayni dosya eszamanli birden cok oturuma dusebilir. Her pick TAZE
			// parseCookieFileErr -> her oturum KENDI slot'u + taze jar'i; paylasilan
			// degisebilir durum YOK, yaris YOK.
			return slot, false
		}
		switch classifyCookieErr(err, p) {
		case cookieErrGone:
			dropCookiePath(p) // dosya YOK: havuzdan dus, mandali ENGELLEMEZ
		case cookieErrPermanent:
			markCookieBroken(p)
		default: // cookieErrTransient
			skipped++ // GECICI: MANDALI ENGELLER
		}
	}
	return nil, unread == 0 && skipped == 0
}

// parseCookieFile — SARMALAYICI (cogunlukla test/tani). Hatayi nil'e cevirir; sinifa
// ihtiyaci olan yollar parseCookieFileErr'i dogrudan cagirir (pickCookieSlot gibi).
func parseCookieFile(path string) *parsedCookieSlot {
	slot, err := parseCookieFileErr(path)
	if err != nil {
		return nil
	}
	return slot
}

// parseCookieFileErr — bir dosyayi okur (JSON ya da Netscape), cerezleri gercek-tarayici cookie
// jar'ina (RFC 6265 + PSL) yukler. Yalniz hedef-sitenin (google.com eTLD+1) cerezleri beslenir;
// expired cerezler jar tarafindan SetCookies-aninda reddedilir (import edilmez). www.google.com'a
// gonderilecek en az bir cerez yoksa hata (dosya kullanilmaz).
//
// Okuma cookieReadFileFn UZERINDEN yapilir (dikis; okuma hatasi/panik test edilebilsin).
func parseCookieFileErr(path string) (*parsedCookieSlot, error) {
	data, err := cookieReadFileFn(path)
	if err != nil {
		return nil, err // GECICI olabilir (AV kilidi); cagiran o turu cerezsiz kosar
	}
	if len(data) == 0 {
		return nil, errCookieEmpty
	}
	entries := parseAnyCookieEntries(data)
	if len(entries) == 0 {
		return nil, errCookieEmpty
	}

	now := time.Now().Unix()
	var prepared []preparedCookie
	for _, e := range entries {
		setHost := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(e.Domain)), ".")
		if setHost == "" || e.Name == "" {
			continue
		}
		// PSL pre-filter (perf/bellek): yalniz hedef-sitenin kayitli-alanina (google.com eTLD+1)
		// ait cerezler saklanir. google.com.tr / youtube.com vb. farkli eTLD+1 -> elenir; public
		// suffix (.com) -> EffectiveTLDPlusOne hata -> host aynen != hedef -> elenir.
		if registrableDomain(setHost) != googleTargetReg {
			continue
		}
		// Sanitize: Go http kutuphanesi cookie name/value'da \x21..\x7E disinda karakter kabul
		// etmez, gecersizleri stdout'a "invalid byte" olarak loglar. Burada ayikla.
		cn := sanitizeCookieName(e.Name)
		cv := sanitizeCookieValue(e.Value)
		if cn == "" {
			continue
		}
		p := e.Path
		if p == "" {
			p = "/"
		}
		c := &http.Cookie{
			Name:     cn,
			Value:    cv,
			Path:     p,
			Secure:   e.Secure,
			HttpOnly: e.HTTPOnly,
		}
		// host-only: acik hostOnly alani (Cookie-Editor) varsa onu kullan; yoksa leading-dot'tan
		// cikar (nokta VAR -> domain-cookie, alt-alanlara gider; nokta YOK -> host-only, yalniz
		// tam host). Domain-cookie'de temizlenmis setHost verilir (jar leading-dot'u zaten strip'ler;
		// ham e.Domain'de bosluk/case -> errIllegalDomain sessiz-drop riski).
		hostOnly := !strings.HasPrefix(strings.TrimSpace(e.Domain), ".")
		if e.HostOnly != nil {
			hostOnly = *e.HostOnly
		}
		if !hostOnly {
			c.Domain = setHost
		}
		// EXPIRY (EXPIRED KONTROLU YOK — suresi dolmus cerez de GONDERILIR): expirationDate VEYA
		// expires (saniye). ms-epoch -> saniye. Suresi DOLMUS cerez de
		// GONDERILIR. Go cookiejar gecmis-Expires'li cerezi SetCookies'te SILER; bu yuzden expired'e
		// Expires KOYMA -> Expires=zero => jar onu OTURUM cerezi (endOfTime) gibi tutar ve her
		// istekte yollar. YALNIZ gelecek-tarihli cerez gercek expiry'sini korur (tur-ici surede
		// dolarsa jar duser). exp<=0 (alan yok / 0 / Playwright -1) -> zaten session. SERP yaniti
		// Set-Cookie'nin canli-expiry'si (session.go ingestSetCookies) AYRI yol -> DEGISMEZ.
		exp := e.ExpirationDate
		if exp == 0 {
			exp = e.Expires
		}
		if exp > 1e12 { // ms epoch -> saniye
			exp /= 1000
		}
		if exp > 0 && int64(exp) > now {
			c.Expires = time.Unix(int64(exp), 0)
		}
		prepared = append(prepared, preparedCookie{c: c, setHost: setHost})
	}
	if len(prepared) == 0 {
		return nil, errCookieNoTarget
	}
	// Dogrulama: www.google.com'a GONDERILEBILIR (RFC 6265 §5.1.3 domain-match) cerez yoksa
	// dosya kullanilmaz -> slot dusurulur (sayim durust: yalniz fiilen cerez gonderen dosyalar).
	// buildJar, newSessionJar DEGIL: ikisi ayni sonucu verir ama burasi dogrulama yolu,
	// cagriliyor -> sonsuz ozyineleme + yigin tasmasi.
	jar := buildJar(prepared)
	if jar == nil || len(jar.Cookies(googleTargetURL)) == 0 {
		return nil, errCookieNoTarget
	}
	return &parsedCookieSlot{cookies: prepared, path: canonicalCookiePath(path)}, nil
}

// parseAnyCookieEntries — ilk baytlara bakıp JSON ([ / {) ise parseJSONEntries, değilse
// parseNetscapeEntries. `head[:8]`+TrimLeft dispatch'i baştaki boşluk/BOM'lu JSON'u Netscape'e
// düşürmez. PSL SÜZMEZ: tüm girdileri döner (süzme yalnız çağıranda).
func parseAnyCookieEntries(data []byte) []CookieEntry {
	head := data
	if len(head) > 8 {
		head = head[:8]
	}
	trimmed := strings.TrimLeft(string(head), " \t\r\n")
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		return parseJSONEntries(data)
	}
	return parseNetscapeEntries(data)
}

func parseJSONEntries(data []byte) []CookieEntry {
	// Ilk bos-olmayan bayta bakip tek geciste dogru sekli sec (cift full-parse yok).
	i := 0
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
		i++
	}
	if i < len(data) && data[i] == '[' {
		var arr []CookieEntry
		if json.Unmarshal(data, &arr) == nil {
			return arr
		}
		return nil
	}
	var wrap cookieJSONFile
	if err := json.Unmarshal(data, &wrap); err == nil {
		if len(wrap.Cookies) > 0 {
			return wrap.Cookies // ham format {cookies:[...]}
		}
		// SARMALI format {storageState:{cookies:[...]}} — ust-seviye bos, ic'e dus.
		if wrap.StorageState != nil && len(wrap.StorageState.Cookies) > 0 {
			return wrap.StorageState.Cookies
		}
	}
	var arr []CookieEntry
	if err := json.Unmarshal(data, &arr); err == nil && len(arr) > 0 {
		return arr
	}
	return nil
}

func parseNetscapeEntries(data []byte) []CookieEntry {
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var entries []CookieEntry
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		// Chrome/Firefox cookies.txt: HttpOnly cerezleri "#HttpOnly_<domain>\t..." satiriyla
		// yazilir — bunlar YORUM DEGIL, gercek cerez (SID/HSID gibi kritik auth). Onek sıyrilir,
		// HttpOnly=true. Diger "#" satirlari gercek yorum -> atla.
		httpOnly := false
		if strings.HasPrefix(line, "#HttpOnly_") {
			line = line[len("#HttpOnly_"):]
			httpOnly = true
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			continue
		}
		exp, _ := strconv.ParseFloat(parts[4], 64)
		entries = append(entries, CookieEntry{
			Name:           parts[5],
			Value:          parts[6],
			Domain:         parts[0], // leading-dot host-only cikarimini besler (parts[1] includeSubdomains ile tutarli)
			Path:           parts[2],
			Secure:         strings.EqualFold(parts[3], "TRUE"),
			HTTPOnly:       httpOnly,
			ExpirationDate: exp,
		})
	}
	return entries
}

// cookieHeaderFromSlot — slotun kok www.google.com Cookie header'i (test/analiz uyumlulugu:
// visCookieFlags vb.). PROD her istek icin Session.cookieHeaderFor(reqURL) kullanir (per-path +
// oturum-ici canli Set-Cookie). Burada taze bir jar kurulur (slot artik jar tutmaz).
func cookieHeaderFromSlot(slot *parsedCookieSlot) string {
	return cookieHeaderFromJar(newSessionJar(slot), googleTargetURL)
}

// loadLines — UA dosyasi gibi dosyalardan satir satir oku
func loadLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		if t != "" && !strings.HasPrefix(t, "#") {
			out = append(out, t)
		}
	}
	return out, sc.Err()
}

// sanitizeCookieName — Go RFC 6265: token chars only. Yasaksa atla.
func sanitizeCookieName(n string) string {
	n = strings.TrimSpace(n)
	if n == "" {
		return ""
	}
	for i := 0; i < len(n); i++ {
		b := n[i]
		// token char: 0x21-0x7E hariç ()<>@,;:\"/[]?={} ve SP/HT
		if b <= 0x20 || b >= 0x7F {
			return ""
		}
		switch b {
		case '(', ')', '<', '>', '@', ',', ';', ':', '\\', '"', '/', '[', ']', '?', '=', '{', '}':
			return ""
		}
	}
	return n
}

// sanitizeCookieValue — gecersiz baytlari yokederek temizle (Go boylesini reddetmez ama loglar).
func sanitizeCookieValue(v string) string {
	v = strings.Trim(v, " \t\r\n\"")
	if v == "" {
		return ""
	}
	// Sadece 0x21..0x7E (0x22 \" ve 0x3B ; haric) izinli; gerisini at.
	b := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == 0x21 || (c >= 0x23 && c <= 0x2B) || (c >= 0x2D && c <= 0x3A) || (c >= 0x3C && c <= 0x5B) || (c >= 0x5D && c <= 0x7E) {
			b = append(b, c)
		}
	}
	return string(b)
}
