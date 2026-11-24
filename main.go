package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config — stdin'den gelen JSON yapilandirma
type Config struct {
	Keyword    string   `json:"keyword"`
	Domain     string   `json:"domain"`
	Proxy      string   `json:"proxy"`
	ProxyList  []string `json:"proxyList"`
	Position   int      `json:"position"` // Sitenizin Konumu (default 1, clamp 1..100)
	Depth      int      `json:"depth"`    // Arama Derinligi (default 2, clamp 1..50)
	Workers    int      `json:"workers"`  // Thread (manuel)
	UAFile     string   `json:"uaFile"`
	CookieFile string   `json:"cookieFile"` // Çerez İMPORT dizini (okunacak çerezler)
	OutputDir  string   `json:"outputDir"`  // gonderilen.txt/debug/.hw YAZILABILIR dizin (userData)
	Debug      bool     `json:"debug"`

	// TEK-ATIS BAKIM KOMUTU (otomasyondan bagimsiz). Bos -> normal otomasyon. Su an tek deger:
	// "clean-expired-cookies" -> CookieFile dizinindeki, icinde suresi-gecmemis Google-Search
	// cerezi kalmamis dosyalari siler (cookieclean.go). DryRun=true -> yalniz say, silme.
	Cmd    string `json:"cmd"`
	DryRun bool   `json:"dryRun"`

	// Sets — COKLU "Anahtar Kelime + Site" seti. Bos ise Keyword/Domain'den tek set uretilir
	// (geriye uyumluluk).
	Sets   []KeywordSet `json:"sets"`
	IPTest bool         `json:"ipTest"`

	// Cihaz/tarayici filtresi (UI segmented seciciler). Bos veya "random" iceren liste =
	// o eksende TUM degerler. Motor activePools'u daraltir (applyProfileFilter).
	Devices  []string `json:"devices"`  // android/ios/windows/mac
	Browsers []string `json:"browsers"` // chrome/safari

	// Lokasyon — UI "Lokasyon" secicisi (ISO-3166 alpha-2 kucuk harf). Accept-Language + browser
	// VM dili BURADAN turer (locales.go); proxy ulkesi arayuz tarafinda AYNI koddan turer.
	// Bos/taninmaz -> tr (fail-safe varsayilan).
	Location string `json:"location"`
}

// Sayaclar (atomic)
type Counters struct {
	Total     uint64
	OK        uint64
	Fail      uint64
	Engel     uint64
	RateLimit uint64 // 429 / ratelimit — UI'da gostermiyoruz, sayilmiyor; sadece sessiz sayim
	// Retry — sayfa-1 SERP GET'inde transport hatasi sonrasi yapilan TAZE-OTURUM denemesi
	// (worker.go). RateLimit ile ayni disiplin: sessiz say, HIT'i etkileme. GEREKLI cunku retry
	// sistematik bozulmayi KARESEL maskeler (gercek %10 hata ~%1 gorunur) ve curl.go transport
	// rc'sini zaten "baglanti hatasi" ardinda gizliyor -> bu sayac olmadan uretimde koruz.
	Retry uint64
}

var (
	cfg      Config
	cnt      Counters
	stopFlag atomic.Bool
	uaList   []string // UA dosyasi verildiyse oradan; yoksa builtin profile.go havuzu kullanilir

	// procStartMono — surec baslangici (monotonik); calm mode zamanlamasi kullanir.
	procStartMono time.Time

	// baseDir — cikti dosyalarinin (debug/ vb.) yazilacagi kok dizin.
	// Program bir child process olarak baslatilir; process'in cwd'si cogu zaman exe'nin
	// yaninda DEGILDIR (kurulum dizini vb.), bu yuzden relative path ile yazilan dosyalar
	// beklenen yerde GORUNMEZ. Cikti dosyalarini exe'nin dizinine sabitleriz.
	baseDir  string
	debugDir string
)

// outputBaseDir — cikti dosyalari icin kok dizin: once exe'nin dizini,
// olmazsa cwd.
func outputBaseDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// staggerMaxMsFor — worker basina baslangic yayilimi (ms) icin ust sinir.
// 100 workerdan az ise 500, degilse 2000.
func staggerMaxMsFor(workers int) int {
	if workers < 100 {
		return 500
	}
	return 2000
}

func main() {
	// Cikti dizinini exe'nin yanina sabitle (child-process cwd sorunu icin).
	baseDir = outputBaseDir()
	debugDir = filepath.Join(baseDir, "debug")

	// Logger'i ilk is olarak baslat (emit cagrilari channel'a gitsin)
	initLogger()
	defer shutdownLogger()

	// stdin'den config oku. Gonderen taraf JSON'i \n olmadan yazabiliyor,
	// bu yuzden newline beklemiyoruz; byte byte birikip JSON'i parse
	// edebildigimiz anda devam ediyoruz. Sonra ayni reader'i STOP icin kullanacagiz.
	reader := bufio.NewReader(os.Stdin)
	cfgBuf := make([]byte, 0, 4096)
	one := make([]byte, 1)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			emit(LogMsg{Type: "error", Message: "Yapılandırma alınamadı (zaman aşımı)."})
			os.Exit(1)
		}
		n, err := reader.Read(one)
		if err != nil && err != io.EOF {
			emit(LogMsg{Type: "error", Message: "Yapılandırma okunamadı: " + err.Error()})
			os.Exit(1)
		}
		if n > 0 {
			cfgBuf = append(cfgBuf, one[0])
			// Newline gorduysek hemen dene
			if one[0] == '\n' {
				if json.Unmarshal(cfgBuf, &cfg) == nil {
					break
				}
			}
			// '}' karakterinden sonra parse denenir (newline yoksa)
			if one[0] == '}' && len(cfgBuf) > 2 {
				if json.Unmarshal(cfgBuf, &cfg) == nil {
					break
				}
			}
		}
		if err == io.EOF {
			if json.Unmarshal(cfgBuf, &cfg) != nil {
				emit(LogMsg{Type: "error", Message: "Yapılandırma bozuk (eksik veri)."})
				os.Exit(1)
			}
			break
		}
	}

	// TEK-ATIS BAKIM KOMUTU (otomasyondan bagimsiz) — normal otomasyon YOLUNA GIRMEDEN once.
	// Proxy/clamp/worker kurulumu YAPILMAZ; runCleanExpiredCookies sonucu emit eder,
	// defer shutdownLogger() (main basi) logCh'i drain edip stdout'a flush eder, main doner.
	if cfg.Cmd == "clean-expired-cookies" {
		runCleanExpiredCookies(cfg.CookieFile, cfg.DryRun)
		return
	}

	// Tek proxy satiri verildiyse, ProxyList bos olabilir; doldur
	if len(cfg.ProxyList) == 0 && strings.TrimSpace(cfg.Proxy) != "" {
		cfg.ProxyList = []string{strings.TrimSpace(cfg.Proxy)}
	}

	// Konum/Derinlik ARTIK OKUNMAZ (analiz + çok-sayfa yürüyüş yok; yalnız standart
	// SERP 1. sayfa). Config.Position/Depth alanları JSON sözleşmesi için DURUR ama
	// motor kullanmaz -> clamp yok. Yalnız Workers default'u kalır.
	if cfg.Workers <= 0 {
		cfg.Workers = 50
	}

	// UI cihaz/tarayici filtresi — worker'lar baslamadan activePools'u daralt (tek yazim,
	// race yok; SERP-sim'e dokunmaz, yalnizca hangi profillerin uretilecegini kisitlar).
	applyProfileFilter(cfg.Devices, cfg.Browsers)

	// Cikti dizini override: packaged'da exe dizini (resources/) SALT-OKUNUR; UI yazilabilir
	// bir dizin verir. baseDir/debugDir bundan sonra yeniden hesaplanir (initDumpFile bu
	// dizine yazar).
	if strings.TrimSpace(cfg.OutputDir) != "" {
		baseDir = strings.TrimSpace(cfg.OutputDir)
		debugDir = filepath.Join(baseDir, "debug")
	}

	// UA listesi (dosya varsa) — sessiz yuklenir, log uretmez.
	if cfg.UAFile != "" {
		if lines, err := loadLines(cfg.UAFile); err == nil && len(lines) > 0 {
			uaList = lines
		}
	}

	// Cookie dosyalari (varsa): startup'ta TUMUNU TEK SEFERDE parse et, in-memory tut.
	// Cycle'da disk read YOK, lock YOK.
	if cfg.CookieFile != "" {
		// Bu satir yalnizca kullaniciya dizinin gorulup gorulmedigini soyler.
		// HAVUZ ONCEDEN KURULMAZ: secim aninda dizin okunur (cookies.go cookieDirPaths).
		if all := scanDir(cfg.CookieFile); len(all) > 0 {
			emit(LogMsg{Type: "info", Message: fmt.Sprintf("Çerezler: %d dosya bulundu", len(all))})
		}
	}

	// Bağlantı kontrol — sayı/detay KULLANICIYA gösterilmez (kısıt: socks/udp/host/proxy asla).
	if len(cfg.ProxyList) == 0 {
		emit(LogMsg{Type: "warn", Message: "Bağlantı bilgisi yok."})
	}

	loc := activeLocale()
	emit(LogMsg{Type: "info", Message: fmt.Sprintf("Lokasyon: %s (%s)", loc.Code, loc.Primary)})

	rand.Seed(time.Now().UnixNano())

	// Dosya loglama KAPALI: gonderilen.txt/debug YAZILMAZ. Yalnizca UI gostergeleri
	// (stdout JSON stat/hit/warn/fail) uretilir. (Debug klasoru yalniz cfg.Debug ile.)
	if cfg.Debug {
		if err := os.MkdirAll(debugDir, 0755); err != nil {
			emit(LogMsg{Type: "error", Message: "Hata ayıklama klasörü oluşturulamadı: " + debugDir + " -> " + err.Error()})
		}
	}

	// IP testi — proxy gerçekten cikiyor mu kontrol et
	if cfg.IPTest && len(cfg.ProxyList) > 0 {
		runIPTest()
	}

	procStartMono = time.Now() // monotonik baslangic (calm mode kullanir)

	// Komut izleyici (stdin satir-bazli: "STOP" durdurur, "CALM" sakin moda gecer)
	go stopWatcher(reader)

	// Stat ticker (her 2sn'de bir hps + ozet)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go statTicker(ctx)

	// Ag motoru init (bellekten yukleme + global init). Yoksa fail-loud.
	// err zaten jenerik (log hijyeni: marka/mekanizma sizmaz) -> tek jenerik mesaj.
	if err := initCurl(); err != nil {
		emit(LogMsg{Type: "error", Message: "Ağ motoru başlatılamadı."})
		shutdownLogger()
		os.Exit(1)
	}

	// ANALIZ YOK: hedefler kurulur (hepsi aktif) ve worker'lar HEMEN baslar.
	// Yalniz standart SERP 1. sayfa; zaman filtresi / derin-SERP / oto-konum / uygunluk-abort yok.
	setupTargets()

	// Worker'lari baslat — START STAGGER: hepsi ayni anda fire etmesin diye
	// her worker baslarken kucuk bir random delay verir (max 2sn'ye yayilir).
	// Bu olmadan 500 worker ilk saniyede 500 TLS handshake yapar, CPU diker
	// ve proxy provider 429 yagdirir.
	var wg sync.WaitGroup
	staggerMaxMs := staggerMaxMsFor(cfg.Workers)
	for i := 1; i <= cfg.Workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			// Worker panigi TUM sureci oldurmesin: recover surec-olumunu engeller. DIKKAT: recover
			// `for !stopFlag.Load()` dongusunun DISINDA, yani panikleyen worker AYAKTA KALMAZ,
			// olur (deferred Close() cozulmede kosar). Debug KAPALI: tam stack + panic-degeri
			// UI'ye BASILMAZ (sizinti yok); yalniz kisa jenerik bilgi.
			defer func() {
				if r := recover(); r != nil {
					emit(LogMsg{Type: "error", Worker: workerID, Message: "Bir işçi beklenmeyen bir hatayla karşılaştı ve atlandı."})
					_ = r
				}
			}()
			// Stagger: workerID'ye gore yayilim. Ayni anda hepsi GET fire etmesin.
			delay := time.Duration((workerID-1)*staggerMaxMs/cfg.Workers) * time.Millisecond
			if delay > 0 {
				time.Sleep(delay)
			}
			var lastDbg time.Time
			for !stopFlag.Load() {
				if workerID > effectiveActiveWorkers() {
					// Sakin mod: bu worker park eder (trafik uretmez), durdurma degil.
					time.Sleep(time.Duration(500+rand.Intn(700)) * time.Millisecond)
					continue
				}
				res := doWorkerCycle(workerID)
				// Debug acikken worker basina SON tur sonucunu throttle'li yaz
				if cfg.Debug && time.Since(lastDbg) >= 3*time.Second {
					writeWorkerDebug(workerID, res)
					lastDbg = time.Now()
				}
				// Cycle sonu jitter: dalga senkronizasyonunu kir
				if j := 5 + rand.Intn(20); j > 0 {
					time.Sleep(time.Duration(j) * time.Millisecond)
				}
			}
		}(i)
	}

	wg.Wait()
	cancel()

	emit(LogMsg{Type: "info", Message: fmt.Sprintf("Otomasyon tamamlandı! Toplam: %d, Captcha: %d, Hatalı: %d",
		atomic.LoadUint64(&cnt.Total),
		atomic.LoadUint64(&cnt.Engel),
		atomic.LoadUint64(&cnt.Fail))})
}

// stopWatcher — stdin'i SATIR bazli okur (config'in trailing \n'i zaten tuketildi).
// UI iki komut gonderir (her ikisi de \n ile biter):
//
//	"CALM\n"  -> sakin moda gec
//	"STOP\n"  -> durdur
//
// Satirlar yuzlerce bayt olabildiginden 64-byte-chunk yerine ReadString('\n').
func stopWatcher(r *bufio.Reader) {
	for {
		line, err := r.ReadString('\n')
		if line != "" { // EOF'ta gelebilen kismi satiri da isle, SONRA err kontrolu
			line = strings.TrimRight(line, "\r\n")
			if strings.Contains(line, "CALM") {
				activateCalmMode()
			} else if strings.Contains(line, "STOP") {
				stopFlag.Store(true)
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// statTicker — 1sn'de bir HPS + sayaclar UI'a gider.
// Bu mesaj UI'a giden ANA istatistik kaynagi. Worker'lar warn/fail icin
// stdout'a JSON yazmiyor (sample disinda), bu yuzden stat'in canli olmasi onemli.
func statTicker(ctx context.Context) {
	const tickMs = 1000
	t := time.NewTicker(tickMs * time.Millisecond)
	defer t.Stop()
	var prevOK uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ok := atomic.LoadUint64(&cnt.OK)
			hps := int(ok - prevOK)
			prevOK = ok
			emit(LogMsg{
				Type:        "stat",
				Total:       atomic.LoadUint64(&cnt.Total),
				OK:          ok,
				Fail:        atomic.LoadUint64(&cnt.Fail),
				Engel:       atomic.LoadUint64(&cnt.Engel),
				HPS:         hps,
				CurrentRank: bestRank(),
			})
		}
	}
}
