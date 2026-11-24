package main

import (
	"errors"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// cookieexhaust.go — CEREZ TUKENDIGINDE OTOMASYON DURUR.
//
// AMAC: cerez dizininde formata uygun cerez dosyasi bittiginde (hic cerez kalmadiginda ya da
// yalnizca bozuk dosyalar kaldiginda) otomasyon durmali.
//
// IKI DAL VAR:
//   (A) havuz BOS  -> "hic cerez dosyasi kalmadi"
//   (B) havuz DOLU ama hepsi bozuk -> "kalan cerez dosyalarinin tamami bozuk"
//
// ⚠ NEDEN "SEC, HATA ALIRSAN ISARETLE, HEPSI ISARETLENINCE DUR" DEGIL: bozuk dosya havuzdan
// HIC CIKMIYOR (slot nil oldugu icin refreshCookieFile ve archiveSlotToDead ikisi de
// s.slot == nil'de erken donuyor). Havuz sabit boyutlu + secim rastgele => KUPON-TOPLAYICI:
// N=103.680 icin E = N·H_N ≈ 1,26 MILYON secim ≈ ~18 GUN gercek cerezsiz trafik. Bu yuzden
// tespit RASTGELE ORNEKLEME degil, ayni cagri icinde DETERMINISTIK SUPURME.

// cookieSweepBudget — TEK CAGRIDA en fazla kac dosya OKUNUR.
//
// `var` (const degil): testlerde ayarlanabilsin diye.
//
// BUTCE SART: ayristirma ~1,1 ms/dosya. 103.680'lik butcesiz tek supurme ~115 sn surerdi ve
// mandal ancak supurme bitince kuruldugu icin cfg.Workers (varsayilan 50) worker'in HEPSI
// kendi supurmesine girerdi => ~5,2 MILYON okuma. Butce + PAYLASILAN bozuk kume ile toplam
// O(N + W·butce): bilinen-bozuk yol okunmadan atlaniyor, yani sinir her cagride ilerliyor.
var cookieSweepBudget = 512

// cookieFreshWindow — bu kadar yeni bir dosya HALA YAZILIYOR olabilir (Explorer kopyasi
// os.ReadDir'e 0 bayt / yarim hâldeyken gorunur).
const cookieFreshWindow = 10 * time.Second

var (
	cookieExhaustedOnce  atomic.Bool  // mandal: TAM BIR KEZ
	cookieExhaustedEmits atomic.Int64 // tukenme emit sayaci
	cookiePoolEverSeen   atomic.Bool  // havuz BIR KEZ dolu goruldu mu
)

// cookieBroken — KALICI bozuk yollar. Anahtar `paths` diliminden gelir; cookieDirPaths her
// girdiyi zaten kanoniklestiriyor, yani ikinci bir canonicalCookiePath NO-OP olurdu.
//
// KILIT SIRASI NORMATIF: cookieBrokenMu bir YAPRAK kilittir — tutulurken cookieDirMu ya da
// cookiePathMutex ASLA alinmaz. sweepPool `dropCookiePath`i (cookieDirMu alir) hicbir kilit
// tutmadan cagirir; dropCookiePath ise forgetCookieBroken'i cookieDirMu'yu BIRAKTIKTAN SONRA
// cagirir. Tam zincir: cookiePathMutex -> cookieDirMu -> cookieBrokenMu, tek yonlu.
//
// RWMutex, Mutex DEGIL: sicak yol (cookieBrokenHas) SALT-OKUR ve supurme dongusunun her
// adiminda cagriliyor. Tam disarlayan bir kilit W=50 worker 103.680'lik kumeyi tararken
// ~5,2M kilit devrini SERILESTIRIRDI.
//
// Korumasiz erisim Go'da panic degil runtime THROW'dur (main.go'daki recover onu YAKALAYAMAZ),
// bu yuzden kilit sart.
//
// BUYUME: en kotu durumda harita korpusun tamamini tutar (~103.680 × ~90 B ≈ 10-20 MB).
var (
	cookieBrokenMu sync.RWMutex
	cookieBroken   = map[string]bool{}
)

func cookieBrokenHas(p string) bool {
	cookieBrokenMu.RLock()
	defer cookieBrokenMu.RUnlock()
	return cookieBroken[p]
}

func markCookieBroken(p string) {
	cookieBrokenMu.Lock()
	cookieBroken[p] = true
	cookieBrokenMu.Unlock()
}

func forgetCookieBroken(p string) {
	cookieBrokenMu.Lock()
	delete(cookieBroken, p)
	cookieBrokenMu.Unlock()
}

// cookieErrClass — parseCookieFileErr hatasinin UC sinifi.
type cookieErrClass int

const (
	cookieErrTransient cookieErrClass = iota // MANDALI ENGELLER (yeniden denenecek)
	cookieErrPermanent                       // bozuk kumeye girer
	cookieErrGone                            // dosya YOK: havuzdan duser, mandali ENGELLEMEZ
)

// classifyCookieErr — ENOENT ile GERCEK gecici hatayi AYIRIR.
//
// ENOENT AYRI SINIF SART: bayat aynada bir yolun used//dead/'e tasinmis (ya da silinmis)
// olmasi NORMAL bir durumdur; onu "gecici" saymak mandali sonsuza dek engellerdi. Diger
// yandan kalici saymak da yanlis olurdu — dosya YOK, bozuk degil.
//
// GECICI SINIF SART: aksi halde her dosya gecici I/O hatasi verirse (50 worker'la EMFILE,
// AV/EDR taramasi, ag paylasimi kesintisi) otomasyon KALICI dururdu — dizin duzeyinde
// onlenen kusurun dosya duzeyinde geri gelmesi.
func classifyCookieErr(err error, p string) cookieErrClass {
	if errors.Is(err, fs.ErrNotExist) {
		return cookieErrGone
	}
	if errors.Is(err, errCookieEmpty) || errors.Is(err, errCookieNoTarget) {
		if isFreshFile(p) {
			return cookieErrTransient // YARIM KOPYA: bir daha denenecek
		}
		return cookieErrPermanent
	}
	return cookieErrTransient // okuma hatasi (AV kilidi, EMFILE, ag)
}

// isFreshFile — mtime son cookieFreshWindow icindeyse dosya HALA YAZILIYOR olabilir.
//
// ⚠ `d >= 0` SART: time.Since GELECEK tarihli bir mtime icin NEGATIF doner ve
// "negatif < 10s" DAIMA true'dur. O sartsiz, gelecek-tarihli tek bir bozuk dosya sonsuza dek
// cookieErrTransient sinifinda kalir -> skipped++ -> allCovered ASLA true olmaz -> (B) dali
// HIC mandallanmaz -> "hic durmaz" deligi. TEK dosya tum korpusu kilitler. Gelecek-tarihli
// mtime bu korpusta gercekci: dosyalar disaridan uretilip kopyalaniyor (archiveName zaten
// fi.ModTime().UnixMilli() okuyor), farkli saat/zaman diliminden gelen ya da arsivden
// cikarilan dosyalar ileri tarihli olabilir.
func isFreshFile(p string) bool {
	fi, err := os.Stat(p)
	if err != nil {
		return false
	}
	d := time.Since(fi.ModTime())
	return d >= 0 && d < cookieFreshWindow
}

// cookieExhaustedMsg — UI'ye giden tek satir.
const cookieExhaustedMsg = "⚠ Çerez dizininde kullanılabilir çerez kalmadı; otomasyon durduruluyor."

// noteCookieExhausted — DURDUR. TAM BIR KEZ.
//
// `neden` mesaja GIRER: iki dal ((A) bos havuz / (B) hepsi bozuk) ancak bu alt dizeyle ayirt
// edilebiliyor — cookieExhaustedMsg ikisinin ORTAK ONEKI.
func noteCookieExhausted(neden string) {
	if !cookieExhaustedOnce.CompareAndSwap(false, true) {
		return
	}
	cookieExhaustedEmits.Add(1)
	emitFn(LogMsg{Type: "error", Message: cookieExhaustedMsg + " (" + neden + ")"})
	stopFlag.Store(true) // MEVCUT mekanizma — UI'in STOP'u ile ayni yol
}

// confirmAndNoteExhausted — HER IKI DAL da buradan gecer. Aynayi TAZELER ve yalniz taze tarama
// da tukenmisligi DOGRULARSA mandallar.
//
// TAZE TARAMA SART: cookieDirTTL (2 sn) bayat bir pencere birakiyor. Son dosya tuketildikten
// hemen sonra yeni dosya eklenirse bayat ayna KALICI durdurma cekerdi.
//
// !scanOK KONTROLU BURADA DA VAR (derinlemesine savunma): cagiranin scanOK'u onbellek isabeti
// yuzunden 2 sn'ye kadar bayat olabilir; karar veren tarama BU.
func confirmAndNoteExhausted(neden string) {
	if cookieExhaustedOnce.Load() {
		return // zaten mandalli: yeniden tarama YOK
	}
	invalidateCookieDirMirror()
	paths, scanOK := cookiePathsWithStatus()
	if !scanOK {
		return
	}
	for _, p := range paths {
		if !cookieBrokenHas(p) {
			return // yeni ya da henuz-bilinmeyen dosya: MANDALLAMA
		}
	}
	noteCookieExhausted(neden)
}

// resetCookieExhaustState — TEST-ONLY sifirlama. `resetCookieDirCache` DEGISMEZ ve bu
// fonksiyon ONA BAGLANMAZ: uretimdeki dogrulayici tarama (confirmAndNoteExhausted) aynayi
// invalidateCookieDirMirror ile tazeliyor; sifirlamayi resetCookieDirCache'e baglasaydik o
// tarama bozuk kumeyi ve everSeen'i silip mekanizmayi KENDI KENDINE IPTAL ETTIRIRDI.
//
// PARAMETRESIZ ve URETIM DOSYASINDA — emsali resetCookieDirCache (cookies.go), o da test-only
// ve parametresiz.
func resetCookieExhaustState() {
	stopFlag.Store(false)
	cookieExhaustedOnce.Store(false)
	cookieExhaustedEmits.Store(0)
	cookiePoolEverSeen.Store(false)
	cookieScanFailed.Store(false)
	cookieSweepBudget = 512
	cookieBrokenMu.Lock()
	cookieBroken = map[string]bool{}
	cookieBrokenMu.Unlock()
}
