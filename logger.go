package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LogMsg — UI'in bekledigi JSON semasi
type LogMsg struct {
	Type        string `json:"type"`
	Worker      int    `json:"worker,omitempty"`
	Total       uint64 `json:"total,omitempty"`
	OK          uint64 `json:"ok,omitempty"`
	Fail        uint64 `json:"fail,omitempty"`
	Engel       uint64 `json:"engel,omitempty"`
	HPS         int    `json:"hps,omitempty"`
	Rank        int    `json:"rank,omitempty"`
	Page        int    `json:"page,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Device      string `json:"device,omitempty"`
	GetStatus   int    `json:"getStatus,omitempty"`
	Click       int    `json:"click,omitempty"`
	Ping        int    `json:"ping,omitempty"`
	Message     string `json:"message,omitempty"`
	CurrentRank int    `json:"currentRank,omitempty"`

	// Clean — "clean-expired-cookies" tek-atis komutunun ilerleme/sonuc sayaclari (cookieclean.go).
	// Yalniz Type "cleanProgress"/"cleanResult" satirlarinda dolar; normal otomasyonda nil -> omit.
	Clean *cleanResult `json:"clean,omitempty"`
}

// Rank frekans takibi — recordOK her cagrildigida ilgili rank'in sayisini arttirir.
// statTicker bestRank() ile EN IYI (en kucuk) rank'i hesaplar ve UI'a yollar.
var rankFreq sync.Map // map[int]*uint64

func bumpRank(rank int) {
	if rank <= 0 {
		return
	}
	v, _ := rankFreq.LoadOrStore(rank, new(uint64))
	atomic.AddUint64(v.(*uint64), 1)
}

// bestRank — GORULEN EN KUCUK rank ("En iyi sira"). Hic hit yoksa 0. Guvensiz ornekler
// bumpRank'e HIC girmedigi icin (recordOK'taki trusted guard), tek bir bozuk olcum
// gostergeyi kalici olarak 1'e kilitleyemez. Yerel biriktirici bilerek minRank adini
// tasir: bestRank olsaydi kendi govdesinde fonksiyon adini golgelerdi.
func bestRank() int {
	minRank := 0
	rankFreq.Range(func(k, v interface{}) bool {
		rk := k.(int)
		if atomic.LoadUint64(v.(*uint64)) == 0 {
			return true
		}
		if minRank == 0 || rk < minRank {
			minRank = rk
		}
		return true
	})
	return minRank
}

// Lock-free logging mimarisi:
// - Worker'lar channel'a basar, hic beklemez (buffer dolu degilse)
// - Tek consumer goroutine stdout (unbuffered) ve gonderilen.txt (bufio) yazar
// - 500 worker icin lock contention sifir, throughput cok daha yuksek
// - warn/fail sampling yok, stdout buffer yok, hizli flush ticker -> loglar UI'a aninda gelir
var (
	logCh       chan LogMsg
	dumpCh      chan HitDetails
	logBufOut   *bufio.Writer
	dumpFile    *os.File
	dumpBuf     *bufio.Writer
	loggerWG    sync.WaitGroup
	loggerOnce  sync.Once
	flushTicker *time.Ticker
)

// initLogger — main'de bir kez cagrilir. Channel + consumer goroutine + flush ticker baslar.
func initLogger() {
	loggerOnce.Do(func() {
		logCh = make(chan LogMsg, 16384)
		dumpCh = make(chan HitDetails, 4096)
		logBufOut = bufio.NewWriterSize(os.Stdout, 32*1024)

		// gonderilen.txt burada ACILMAZ. initLogger main'in EN BASINDA, config
		// daha okunMADAN cagriliyor; o yuzden dump dosyasi initDumpFile() ile
		// config parse edildikten SONRA (cfg.Debug biliniyorken) acilir.
		// Debug kapaliyken dumpFile/dumpBuf nil kalir -> disk'e HIC hit logu yazilmaz.

		// Stdout JSON consumer - TEK goroutine ile flush (bufio goroutine-safe degil).
		// select ile timer + msg birlikte islenir, race yok.
		flushTicker = time.NewTicker(80 * time.Millisecond)
		loggerWG.Add(1)
		go func() {
			defer loggerWG.Done()
			defer logBufOut.Flush()
			for {
				select {
				case m, ok := <-logCh:
					if !ok {
						return
					}
					b, err := json.Marshal(m)
					if err != nil {
						continue
					}
					logBufOut.Write(b)
					logBufOut.WriteByte('\n')
				case <-flushTicker.C:
					logBufOut.Flush()
				}
			}
		}()

		// Dump consumer - select ile, TEK goroutine flush
		loggerWG.Add(1)
		go func() {
			defer loggerWG.Done()
			dumpTicker := time.NewTicker(250 * time.Millisecond)
			defer dumpTicker.Stop()
			defer func() {
				if dumpBuf != nil {
					dumpBuf.Flush()
				}
				if dumpFile != nil {
					dumpFile.Close()
				}
			}()
			for {
				select {
				case d, ok := <-dumpCh:
					if !ok {
						return
					}
					if dumpBuf != nil {
						writeDumpRaw(dumpBuf, d)
					}
				case <-dumpTicker.C:
					if dumpBuf != nil {
						dumpBuf.Flush()
					}
				}
			}
		}()
	})
}

// initDumpFile — config parse edildikten SONRA main'de cagrilir. gonderilen.txt'yi
// HER ZAMAN (Debug'tan bagimsiz) exe'nin yaninda acar; her istek satiri buraya yazilabilir.
// Acilamazsa dumpBuf nil kalir (yazim sessizce dusurulur).
func initDumpFile() {
	path := filepath.Join(baseDir, "gonderilen.txt")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	dumpFile = f
	dumpBuf = bufio.NewWriterSize(f, 256*1024)
}

// shutdownLogger — main sonunda cagrilir
func shutdownLogger() {
	if flushTicker != nil {
		flushTicker.Stop()
	}
	if logCh != nil {
		close(logCh)
	}
	if dumpCh != nil {
		close(dumpCh)
	}
	loggerWG.Wait()
}

// emitFn — emit uzerine test dikisi (indirection): testler bu degiskeni degistirerek
// emit cagrilarini yakalayabilir. Uretimde dogrudan emit'tir.
var emitFn = emit

// emit — channel'a JSON gonder. Channel dolu ise dusurur (non-blocking).
// 500 worker yarisirken stdout I/O bottleneck olmasin diye drop'a izin verir.
func emit(m LogMsg) {
	if logCh == nil {
		// Fallback (init henuz cagrilmamissa)
		b, _ := json.Marshal(m)
		os.Stdout.Write(b)
		os.Stdout.Write([]byte("\n"))
		return
	}
	select {
	case logCh <- m:
	default:
		// Buffer dolu; dusur. Stat ve hit JSON'lari kritik degil, UI yine guncel kalir.
	}
}

// recordOK — sayaclari arttirip emit eder
// trusted=false ise sira SAYIMI guvenilmez: hit ve tiklama normal kaydedilir ama ornek
// sira istatistigine (rankFreq) GIRMEZ.
func recordOK(worker, rank, page int, domain, device string, getStatus, clickStatus, pingStatus int, trusted bool) {
	atomic.AddUint64(&cnt.Total, 1)
	atomic.AddUint64(&cnt.OK, 1)
	if trusted {
		bumpRank(rank)
	}
	emit(LogMsg{
		Type:      "hit",
		Worker:    worker,
		Total:     atomic.LoadUint64(&cnt.Total),
		OK:        atomic.LoadUint64(&cnt.OK),
		Fail:      atomic.LoadUint64(&cnt.Fail),
		Rank:      rank,
		Page:      page,
		Domain:    domain,
		Device:    device,
		GetStatus: getStatus,
		Click:     clickStatus,
		Ping:      pingStatus,
	})
}

func recordFail(worker int, msg string, getStatus int) {
	atomic.AddUint64(&cnt.Total, 1)
	atomic.AddUint64(&cnt.Fail, 1)
	emit(LogMsg{
		Type:      "fail",
		Worker:    worker,
		Total:     atomic.LoadUint64(&cnt.Total),
		OK:        atomic.LoadUint64(&cnt.OK),
		Fail:      atomic.LoadUint64(&cnt.Fail),
		Message:   msg,
		GetStatus: getStatus,
	})
}

func recordWarn(worker int, msg string, getStatus int) {
	atomic.AddUint64(&cnt.Total, 1)
	atomic.AddUint64(&cnt.Engel, 1)
	emit(LogMsg{
		Type:      "warn",
		Worker:    worker,
		Total:     atomic.LoadUint64(&cnt.Total),
		OK:        atomic.LoadUint64(&cnt.OK),
		Fail:      atomic.LoadUint64(&cnt.Fail),
		Message:   msg,
		GetStatus: getStatus,
	})
}

// HitDetails — gonderilen.txt insan-okur dump'i icin tum detay
type HitDetails struct {
	// RawLine set edilmisse, writeDumpRaw diger tum alanlari YOK SAYAR ve sadece
	// bu tek satiri yazar. Istek-bazli (her cycle) log satirlari icin kullanilir.
	RawLine string

	HitNo      uint64
	Worker     int
	Sayfa      int
	HtmlSira   int
	GercekSira int
	Profile    Profile
	Proxy      string

	GetURL    string
	GetStatus int
	GetSize   int

	ClickURL    string
	ClickStatus int
	ClickBody   []byte

	PingURL    string
	PingStatus int
	PingFrom   string
	PingTo     string

	CookieHeader string // gonderilen Cookie header'i (google cookie'leri)
}

// writeDump — channel'a gonder, hic bekleme. Debug'tan BAGIMSIZ: her hit yazilir.
func writeDump(d HitDetails) {
	if dumpCh == nil {
		return
	}
	select {
	case dumpCh <- d:
	default:
		// Buffer dolu, dump'i dusur
	}
}

// writeReqLine — istek-bazli TEK satir log'u gonderilen.txt'ye ekler. Her worker
// turunun sonucu (HIT olsun olmasin) buraya bir satir olarak yazilir.
func writeReqLine(s string) {
	if s == "" {
		return
	}
	writeDump(HitDetails{RawLine: s})
}

// writeDumpRaw — gercek dosyaya yazici (sadece dump consumer goroutine cagirir, lock yok)
func writeDumpRaw(w *bufio.Writer, d HitDetails) {
	// Istek-bazli tek satir log: RawLine set edilmisse sadece onu yaz, cik.
	if d.RawLine != "" {
		w.WriteString(d.RawLine)
		return
	}
	ts := time.Now().Format("15:04:05")
	bar := strings.Repeat("=", 80)
	fmt.Fprintln(w)
	fmt.Fprintln(w, bar)
	fmt.Fprintf(w, "HIT#%d W:%d S:%d HtmlSira:%d GercekSira:%d GET:%d CLICK:%d PING:%d [%s]\n",
		d.HitNo, d.Worker, d.Sayfa, d.HtmlSira, d.GercekSira,
		d.GetStatus, d.ClickStatus, d.PingStatus, ts)
	fmt.Fprintln(w, bar)
	fmt.Fprintf(w, "Worker     : W:%d\n", d.Worker)
	// Baglanti (proxy) satiri yok — socks/udp/host hic yazilmaz.
	fmt.Fprintf(w, "Sayfa      : %d | HTML Sira: %d | Gercek Sira: %d\n", d.Sayfa, d.HtmlSira, d.GercekSira)
	ua := d.Profile.UAOverride
	if ua == "" {
		ua = "(varsayilan)"
	}
	fmt.Fprintf(w, "Cihaz      : %s\n", d.Profile.UATipi())
	fmt.Fprintf(w, "User-Agent : %s\n", ua)

	// GET
	fmt.Fprintln(w, "\n--- GET REQUEST ---")
	fmt.Fprintf(w, "URL        : %s\n", d.GetURL)
	fmt.Fprintf(w, "Status     : %d | HTML: %d bytes\n", d.GetStatus, d.GetSize)

	// CLICK (form 'b': /url? wrapper GET navigasyonu — bos ise atlandi)
	fmt.Fprintln(w, "\n--- CLICK (GET /url? wrapper) ---")
	if d.ClickURL != "" {
		fmt.Fprintf(w, "URL        : %s\n", d.ClickURL)
		fmt.Fprintf(w, "Status     : %d\n", d.ClickStatus)
	} else {
		fmt.Fprintln(w, "(wrapper yok — yalniz PING beacon)")
	}

	// PING (form 'a': anchor ping attribute — bos ise atlandi)
	fmt.Fprintln(w, "\n--- PING (text/ping beacon) ---")
	if d.PingURL != "" {
		fmt.Fprintf(w, "URL        : %s\n", d.PingURL)
		fmt.Fprintf(w, "Status     : %d\n", d.PingStatus)
		fmt.Fprintf(w, "Ping-From  : %s\n", d.PingFrom)
		fmt.Fprintf(w, "Ping-To    : %s\n", d.PingTo)
		if d.PingStatus == 204 {
			fmt.Fprintln(w, "Response   : (204 No Content, beklenen normal sonuc)")
		}
	} else {
		fmt.Fprintln(w, "(ping attribute yok — yalniz CLICK)")
	}

	// COOKIE (gonderilen)
	if d.CookieHeader != "" {
		fmt.Fprintln(w, "\n--- COOKIE (gonderilen, google.com) ---")
		for _, c := range strings.Split(d.CookieHeader, "; ") {
			if c != "" {
				fmt.Fprintf(w, "  %s\n", c)
			}
		}
	}
	fmt.Fprintln(w)
}
