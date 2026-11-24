package main

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

// Session — bir worker turunun kimligi. Transport artik curl-impersonate (curl.go); burada
// normalize edilmis proxy URL'i + per-session GERCEK-TARAYICI cookie jar'i tutulur. jar tur
// boyunca yanit Set-Cookie ile guncellenir (STRP rotasyonu) ve her istek KENDI URL'ine gore
// (per-path) sorgulanir — %100 tarayıcı davranisi.
type Session struct {
	Proxy string         // normalize edilmis curl proxy URL'i (http://user:pass@ip:port | socks5h://...)
	jar   http.CookieJar // per-session gercek-tarayici jar (nil olabilir: cerez yoksa)
	Share uintptr        // worker-turu curl_share: tur-ici TUM istekler (SERP+ping) AYNI cikis IP

	// slot: jar'in kuruldugu cerez dosyasi (DIZINDEN rastgele secilir; nil olabilir: cerez yoksa).
	// Oturum sonunda dosya TASINMAZ, havuzda kalir (yeniden secilebilir).
	slot *parsedCookieSlot

	// closeHook — YALNIZ TEST seam'i: Close() cagrildiginda tetiklenir. Prod'da nil.
	// (Share==0 iken Close() gozlemlenebilir hicbir sey yapmadigindan, testlerin kapanisi
	// dogrulamasi icin gereklidir.)
	closeHook func()

	// closed — TAM BIR KEZ kapanis: `closeHook`un cift atesini onler ve `freeShare`i bir kez
	// kosturur. Close() idempotent DEGIL ve cift kapama GERCEKTEN oluyor: retry'nin HATA dali
	// basarisiz oturumu ACIKCA kapatir, newSessionFn() HATA DONERSE `*sess` degismez ve defer
	// AYNI oturumu ikinci kez kapatir.
	closed atomic.Bool
}

// cookieHeaderFor — reqURL icin jar'dan Cookie header'i ("name=v; name=v"; RFC 6265 §5.1.3
// domain+path match + §5.4 sira + canli expiry). jar nil / URL hatasi -> "".
func (s *Session) cookieHeaderFor(reqURL string) string {
	if s == nil || s.jar == nil {
		return ""
	}
	u, err := url.Parse(reqURL)
	if err != nil {
		return ""
	}
	return cookieHeaderFromJar(s.jar, u)
}

// ingestSetCookies — yanit Set-Cookie'lerini jar'a isle (gercek tarayici; oturum-ici rotasyon:
// SERP GET yaniti taze STRP verir -> sonraki beacon/ping onu gonderir). jar RFC 6265 uygular:
// reqURL host'una domain-match etmeyen cerezi REDDEDER, gecmis-expiry Set-Cookie'yi SILER,
// session cerezini tutar. jar nil / bos / URL hatasi -> no-op.
func (s *Session) ingestSetCookies(reqURL string, lines []string) {
	if s == nil || s.jar == nil || len(lines) == 0 {
		return
	}
	u, err := url.Parse(reqURL)
	if err != nil {
		return
	}
	resp := &http.Response{Header: http.Header{"Set-Cookie": lines}}
	cookies := resp.Cookies()
	s.jar.SetCookies(u, cookies)
}

// newSession — KOSULSUZ RASTGELE rotating proxy (getCurrentProxy) + rastgele cookie slot +
// tur-scope share. Share (curl_share, CURL_LOCK_DATA_CONNECT) turdaki SERP GET + click/ping'i
// AYNI baglantida tutar -> gateway per-BAGLANTI rotate ettigi icin tur-ici cikis IP KORUNUR
// (impression==click IP; sticky kaldirildi ama bu mekanizma DURUYOR).
func newSession() (*Session, error) {
	if err := initCurl(); err != nil {
		return nil, err
	}
	prox, err := parseProxy(getCurrentProxy())
	if err != nil {
		return nil, err
	}
	// Cerez slotu: DIZINDEN KOSULSUZ RASTGELE (cookies.go pickCookieSlot). Ayristirilamayan
	// dosya -> nil -> CEREZSIZ tur (isaretleme/yeniden deneme YOK).
	//
	// TUKENME KONTROLU pickCookieSlot'tan SONRA: mandali TETIKLEYEN cagri da hata doner.
	//
	// SIRA: pickCookieSlot, initCurl/parseProxy'nin ALTINDA kalir. Bos proxy listesinde main.go
	// yalniz UYARI basip devam ettigi icin proxy'siz kosu mumkundur; parseProxy once patlarsa
	// gercek ariza ("proxy yok") maskelenmez, "cerez kalmadi" yanlis tanisina donmez.
	//
	// Cagiranlar bu dali zaten isliyor (recordFail/return).
	slot := pickCookieSlot()
	if cookieExhaustedOnce.Load() {
		return nil, errCookieExhausted
	}
	jar := newSessionJar(slot) // per-session taze jar (slot nil -> nil; cerezsiz oturum)
	return &Session{
		Proxy: prox,
		jar:   jar,
		Share: newShare(), // 0 olabilir (fail-open: paylasimsiz devam)
		slot:  slot,       // cerez-refresh: basarida BU dosyanin ustune yazilir
	}, nil
}

// getCurrentProxy — proxy listesinden KOSULSUZ RASTGELE. Bos ise "". Kullanim takibi YOK:
// ayni proxy es zamanli birden cok oturuma verilebilir (rotating proxy -> her istek farkli
// cikis IP, gateway per-request rotate eder).
func getCurrentProxy() string {
	if len(cfg.ProxyList) == 0 {
		return ""
	}
	return cfg.ProxyList[rand.Intn(len(cfg.ProxyList))]
}

// parseProxy — proxy satirini curl SOCKS5-UDP proxy URL'ine cevirir. H3/QUIC = UDP; yalniz
// SOCKS5 (UDP ASSOCIATE) yapabilir -> http/https/socks4 REDDEDILIR (UDP yapamaz, fail-loud).
//
//	socks5://... | socks5h://...  -> socks5h://...            (proxy-tarafi DNS)
//	user:pass@host:port           -> socks5h://user:pass@host:port
//	ip:port | ip:port:user:pass   -> socks5h://...            (semasiz -> SOCKS5 varsayimi)
//	http/https/socks4 semali      -> HATA (UDP degil)
func parseProxy(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("proxy gerekli")
	}
	if strings.Contains(p, "://") {
		low := strings.ToLower(p)
		if strings.HasPrefix(low, "socks5://") || strings.HasPrefix(low, "socks5h://") {
			return forceRemoteDNSScheme(p), nil
		}
		// H3/QUIC = UDP: http/https/socks4 UDP ASSOCIATE yapamaz -> REDDET (fail-loud).
		return "", fmt.Errorf("H3 icin yalniz SOCKS5-UDP proxy")
	}
	// Semasiz -> SOCKS5 (UDP-only varsayimi; DNS proxy-tarafinda -> socks5h).
	if strings.Contains(p, "@") {
		return forceRemoteDNSScheme("socks5://" + p), nil
	}
	parts := strings.Split(p, ":")
	switch len(parts) {
	case 2: // host:port -> socks5h
		return forceRemoteDNSScheme("socks5://" + p), nil
	case 4: // host:port:user:pass -> socks5h://user:pass@host:port
		u := url.URL{Scheme: "socks5", User: url.UserPassword(parts[2], parts[3]), Host: parts[0] + ":" + parts[1]}
		return forceRemoteDNSScheme(u.String()), nil
	default:
		return "", fmt.Errorf("gecersiz proxy formati: %s", maskProxy(p))
	}
}

// forceRemoteDNSScheme — SOCKS proxy'lerde hedef DNS'i proxy-tarafinda cozdur (yerel sizinti yok).
func forceRemoteDNSScheme(u string) string {
	low := strings.ToLower(u)
	switch {
	case strings.HasPrefix(low, "socks5://"):
		return "socks5h://" + u[len("socks5://"):]
	case strings.HasPrefix(low, "socks4://"):
		return "socks4a://" + u[len("socks4://"):]
	default:
		return u
	}
}

// Close — tur-scope curl_share'i serbest birak (defer sess.Close()).
// Tur bittiginde tum easy handle'lar zaten bitmis (curlDo defer cleanup). Proxy iadesi YOK
// (getCurrentProxy durumsuz).
func (s *Session) Close() {
	// TAM BIR KEZ: cift kapama (retry'nin HATA dali + defer) olabilir. Bkz. `closed` alani.
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	if s.closeHook != nil {
		s.closeHook()
	}
	if s.Share != 0 {
		freeShare(s.Share)
		s.Share = 0
	}
	// Oturum sonunda slot TASINMAZ/arsivlenmez; dosya havuzda kalir (yeniden secilebilir).
}

// slotPath — oturumun cerez slot DOSYASI (kimlik). Icerik DEGIL, yalniz kaynak yolu; canli
// tanida "organik SERP gelen turlar hangi cerez slotlarindan geliyor" ayristirmasi icin.
func (s *Session) slotPath() string {
	if s == nil || s.slot == nil {
		return ""
	}
	return s.slot.path
}
