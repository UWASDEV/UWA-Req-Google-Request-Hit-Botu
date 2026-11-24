package main

import (
	"strings"
)

// click.go — modern JS-SERP tiklama/beacon (curl-impersonate). ved/ei/sca_esv
// SENTEZLENMEZ: CLICK href'in /url? wrapper'ina, PING anchor'in ping attribute'una
// atilir. sec-ch-ua/accept(base)/UA impersonate default'undan; burada override/ekleme.

// doClick — form 'b': href bir /url? wrapper ise Google'a tiklama kaydi.
// Wrapper'a GET NAVIGATION yapilir (Google /url? GET bekler; POST'u click SAYMAZ):
//   - isPost:false, sec-fetch-mode:navigate, sec-fetch-dest:document, sec-fetch-user:?1,
//     upgrade-insecure-requests:1, sec-fetch-site:same-origin (wrapper google.com == serp).
//   - content-type/origin/cache-control YOK (GET navigasyonu, form-submit degil).
//   - followRedirect:false (minimal — Google 302 doner, tiklama kaydi orada olusur;
//     hedefe gidilmez). serpURL = Referer.
func doClick(s *Session, p Profile, clickURL, serpURL string) (int, []byte, error) {
	status, _, body, err := doClickLoc(s, p, clickURL, serpURL)
	return status, body, err
}

// doClickLoc — doClick ile AYNI istek (H3, followRedirect:false, ayni basliklar/IP); ek olarak
// Google'in 302 yanitindaki "Location" basligini (gercek inis URL'i) de dondurur. Tiklama hala
// Google'in 302'sinde kaydedilir ("minimal"); inis URL'i ayri bir best-effort ZIYARET icin
// kullanilir (worker.go). Yeni biciminde (/goto?url=<opak>) hedefin derin adresi SERP HTML'inde
// yok; yalniz bu 302 Location'inda var.
func doClickLoc(s *Session, p Profile, clickURL, serpURL string) (status int, location string, body []byte, err error) {
	resp, err := curlDoFn(curlReq{
		url:            clickURL,
		proxy:          s.Proxy,
		impersonate:    p.Target,
		uaOverride:     p.UAOverride,
		acceptEnc:      p.AcceptEnc,
		headers:        buildClickHeaders(s, p, serpURL, clickURL),
		isPost:         false, // GET navigation — KOL B ana fix (POST DEGIL)
		followRedirect: false, // minimal: Google 302 = tiklama kaydi (inis ayri ziyaretle getirilir)
		timeoutMs:      30000,
		share:          s.Share, // SERP GET ile AYNI cikis IP (attribution)
	})
	if err != nil {
		return 0, "", nil, err
	}
	s.ingestSetCookies(clickURL, resp.setCookies) // gercek tarayici: yanit Set-Cookie -> jar
	return resp.status, resp.location, resp.body, nil
}

// visitTargetH2 — best-effort hedef ZIYARETI (H2-over-TLS, H1.1 fallback; sonuc siteleri cogu zaman
// H3 konusmaz). Google'in tiklama atfinin DISINDA: inis sayfasini gercek bir navigasyon gibi yukler
// (yonlendirmelerini izler), govdeyi atar. Hata/zaman-asimi cagirani ETKILEMEZ -> tur yine HIT
// (tiklama zaten /goto GET'i + ping ile kaydedildi). headers cagirandan gelir: browser modu
// buildClickHeaders (same-origin; mevcut davranis bayt-bayt korunur), request modu buildVisitHeaders
// (cross-site). curl_share YOK -> taze TCP; ziyaret, google H3 isteklerinden farkli proxy
// IP'sinden cikabilir (atif disi oldugu icin kabul). Yanit Set-Cookie'leri jar'a host-kapsamli iner
// (google'a gitmez; cookies.go/session.go).
func visitTargetH2(s *Session, p Profile, targetURL string, headers []string) (int, error) {
	resp, err := curlDoFn(curlReq{
		url:            targetURL,
		proxy:          s.Proxy,
		impersonate:    p.Target,
		uaOverride:     p.UAOverride,
		acceptEnc:      p.AcceptEnc,
		headers:        headers,
		followRedirect: true, // hedefin kendi www/https yonlendirmelerini izle (curl MAXREDIRS=3)
		timeoutMs:      20000,
		httpVersion:    2, // H2-over-TLS (H1.1 fallback) — hedef H3 konusmaz
	})
	if err != nil {
		return 0, err
	}
	s.ingestSetCookies(targetURL, resp.setCookies)
	return resp.status, nil
}

// buildClickHeaders — form 'b' wrapper GET navigasyonu header'lari (test edilebilir). reqURL:
// istegin URL'i (cookie jar per-path sorgusu; serpURL yalniz Referer).
func buildClickHeaders(s *Session, p Profile, serpURL, reqURL string) []string {
	var headers []string
	// Chrome CH (sec-ch-ua-mobile + high-entropy + downlink/rtt); Safari'de nil.
	headers = append(headers, buildClientHints(p)...)
	headers = append(headers,
		"accept: "+navAccept(p),
		"accept-language: "+chromeAcceptLanguage(),
		"referer: "+serpURL,
		"sec-fetch-site: same-origin",
		"sec-fetch-mode: navigate",
		"sec-fetch-dest: document",
	)
	// sec-fetch-user: Chromium/Gecko user-click'te gonderir; WebKit (Safari) ASLA
	// gondermez. upgrade-insecure-requests her iki engine'de navigasyonda gonderilir.
	if p.IsChrome {
		headers = append(headers, "sec-fetch-user: ?1")
	}
	headers = append(headers, "upgrade-insecure-requests: 1")
	if ch := s.cookieHeaderFor(reqURL); ch != "" {
		headers = append(headers, "cookie: "+ch)
	}
	return headers
}

// buildVisitHeaders — hedef ZIYARETI (visitTargetH2) icin CAPRAZ-SITE navigasyon basliklari. Google
// sonucundan hedef siteye gercek bir tiklama-navigasyonunu taklit eder; buildClickHeaders'tan iki
// yapisal fark:
//   - sec-fetch-site: CROSS-SITE (buildClickHeaders same-origin; o, google /goto wrapper'i icin DOGRU
//     ama hedef site icin yanlis olurdu).
//   - referer: https://www.google.com/ — Google dis-tiklama referrer-policy'si (strict-origin): yalniz
//     KOKEN gider, ANAHTAR KELIME (SERP sorgusu) hedefe SIZMAZ.
//
// cookie: yalniz hedef host'un jar cerezi (cookieHeaderFor(targetURL)); ilk ziyarette bos, Google
// cerezi GITMEZ (jar host-kapsamli). reqURL=targetURL.
func buildVisitHeaders(s *Session, p Profile, targetURL string) []string {
	var headers []string
	headers = append(headers, buildClientHints(p)...)
	headers = append(headers,
		"accept: "+navAccept(p),
		"accept-language: "+chromeAcceptLanguage(),
		"referer: https://www.google.com/",
		"sec-fetch-site: cross-site",
		"sec-fetch-mode: navigate",
		"sec-fetch-dest: document",
	)
	if p.IsChrome {
		headers = append(headers, "sec-fetch-user: ?1")
	}
	headers = append(headers, "upgrade-insecure-requests: 1")
	if ch := s.cookieHeaderFor(targetURL); ch != "" {
		headers = append(headers, "cookie: "+ch)
	}
	return headers
}

// doPing — form 'a': anchor'in ping attribute'una hyperlink-audit beacon'i (POST
// text/ping, body "PING"). Ping-From = SERP URL, Ping-To = dest. Redirect FOLLOW yok.
// impersonate navigasyon default'undaki sec-fetch-user/upgrade-insecure-requests
// beacon'da olmamali -> "Header;" idiom'u ile kaldirilir.
func doPing(s *Session, p Profile, pingURL, pingFrom, pingTo string) (int, []byte, error) {
	resp, err := curlDo(curlReq{
		url:            pingURL,
		proxy:          s.Proxy,
		impersonate:    p.Target,
		uaOverride:     p.UAOverride,
		acceptEnc:      p.AcceptEnc,
		headers:        buildPingHeaders(s, p, pingURL, pingFrom, pingTo),
		body:           []byte("PING"),
		isPost:         true,
		followRedirect: false,
		timeoutMs:      30000,
		share:          s.Share, // SERP GET ile AYNI cikis IP (click attribution)
	})
	if err != nil {
		return 0, nil, err
	}
	s.ingestSetCookies(pingURL, resp.setCookies) // gercek tarayici: yanit Set-Cookie -> jar
	return resp.status, resp.body, nil
}

// buildPingHeaders — form 'a' hyperlink-audit ping header'lari (Chrome /url? POST text/ping):
//   - referer YOK: Chrome hyperlink-audit ping'inde Referer GONDERILMEZ (ping-from onun yerine
//     gecer).
//   - cache-control: max-age=0 (Chrome ping'de var).
//   - sec-ch-ua-full-version: full-version-list'e EK tekil (Chrome ping'de var).
//   - sec-fetch-user/upgrade-insecure-requests YOK (beacon) — "Header;" ile kaldir.
//
// (x-browser-channel/year/validation/copyright: Chrome-private, uretilemedi -> atlandi. SERP'te
//
//	de yok ve SERP calisiyor -> click icin de zorunlu degil.)
func buildPingHeaders(s *Session, p Profile, reqURL, pingFrom, pingTo string) []string {
	var headers []string
	// Chrome CH (sec-ch-ua-mobile + high-entropy + downlink/rtt); Safari'de nil.
	headers = append(headers, buildClientHints(p)...)
	if p.IsChrome {
		// Chrome /url? ping: full-version-list'e EK tekil full-version.
		headers = append(headers, `sec-ch-ua-full-version: "`+p.Build.FullVersion+`"`)
	}
	headers = append(headers,
		"accept: */*",
		"accept-language: "+pingAcceptLanguage(),
		"cache-control: max-age=0",
		"content-type: text/ping",
		"origin: https://www.google.com",
		"ping-from: "+pingFrom,
		"ping-to: "+pingTo,
		"priority: u=4, i",
		"sec-fetch-dest: empty",
		"sec-fetch-mode: no-cors",
		"sec-fetch-site: same-origin",
		"sec-fetch-user;",            // beacon'da yok
		"upgrade-insecure-requests;", // beacon'da yok
	)
	if ch := s.cookieHeaderFor(reqURL); ch != "" {
		headers = append(headers, "cookie: "+ch)
	}
	return headers
}

// isWrapperHref — href bir Google tiklama-yonlendirici wrapper'i mi (CLICK gerekir mi).
// /url? (masaustu/mobil cogu SERP) + /goto.php? (bazi device/browser SERP surumleri).
// /aclk? reklamdir, organicDest'te ayri elenir (burada wrapper sayilmaz — CLICK reklam
// icin tetiklenmez).
func isWrapperHref(href string) bool {
	return strings.Contains(href, "/url?") || strings.Contains(href, "/goto.php?") ||
		IsOpaqueWrapper(href)
}
