package main

import (
	"fmt"
	"net/url"
	"strings"
)

// buildSearchURL — standart FILTRESIZ omnibox SERP URL'si: yalniz 1. sayfa, `as_qdr`/`tbs`
// yok. Uretim doWorkerCycle dogrudan buildSearchURLRaw'i cagirir; bu sarmalayici
// test-uyumluluk icin durur ve buildSearchURLRaw ile BAYT-BAYT AYNI sonuc verir.
func buildSearchURL(keyword string, sourceID string, page int, gsLcrp string) string {
	return buildSearchURLRaw(keyword, sourceID, page, gsLcrp)
}

// buildSearchURLRaw — omnibox SERP URL'si (FILTRESIZ). Standart 1. sayfa istegi budur.
func buildSearchURLRaw(keyword string, sourceID string, page int, gsLcrp string) string {
	q := url.QueryEscape(keyword)
	// sourceID dogrudan: chrome-mobile (Android) | chrome (Windows) | safari (iOS/macOS).
	srcParam := sourceID
	if srcParam == "" {
		srcParam = "chrome-mobile"
	}
	// Param sirasi: q, oq, gs_lcrp (Chrome omnibox impression), sourceid, ie.
	// gs_lcrp Base64Url (encode-safe). Yalniz page 1 (omnibox); sonraki sayfalar pagination.
	u := "https://www.google.com/search?q=" + q + "&oq=" + q
	if gsLcrp != "" && page == 1 {
		u += "&gs_lcrp=" + gsLcrp
	}
	u += "&sourceid=" + srcParam + "&ie=UTF-8"
	if page > 1 {
		u += fmt.Sprintf("&start=%d", (page-1)*10)
	}
	return u
}

// doGet — Google SERP GET (curl-impersonate). UA + sec-ch-ua + accept + accept-encoding
// impersonate default'undan; burada yalnizca override/ekleme header'lar verilir.
// GERCEK TARAYICI: cerez per-path jar'dan (cookieHeaderFor) + yanit Set-Cookie jar'a islenir
// (ingestSetCookies) — SERP GET'in STRP rotasyonu sonraki beacon/ping'e akar.
func doGet(s *Session, p Profile, searchURL, referer string) (int, string, error) {
	var headers []string
	// Chrome client-hints (sec-ch-ua-mobile override + high-entropy + downlink/rtt);
	// Safari'de nil (CH yok). Low-entropy sec-ch-ua/-platform DLL default'undan.
	headers = append(headers, buildClientHints(p)...)
	// Dogal gecis: referer = ilk sayfa icin google ana sayfa, sonraki sayfalar icin
	// bir onceki SERP (worker prevURL zinciri). sec-fetch-site same-origin (google->google).
	if referer == "" {
		referer = "https://www.google.com/"
	}
	headers = append(headers,
		"accept-language: "+chromeAcceptLanguage(),
		"sec-fetch-site: same-origin",
		"referer: "+referer,
	)
	if ch := s.cookieHeaderFor(searchURL); ch != "" {
		headers = append(headers, "cookie: "+ch)
	}

	resp, err := curlDo(curlReq{
		url:            searchURL,
		proxy:          s.Proxy,
		impersonate:    p.Target,
		uaOverride:     p.UAOverride,
		acceptEnc:      p.AcceptEnc,
		headers:        headers,
		followRedirect: true,
		timeoutMs:      30000,
		share:          s.Share, // tur-ici IP tutarliligi (SERP==click IP)
	})
	if err != nil {
		return 0, "", err
	}
	s.ingestSetCookies(searchURL, resp.setCookies) // gercek tarayici: yanit Set-Cookie -> jar (STRP)
	return resp.status, string(resp.body), nil
}

// normalizeDomain — kullanicinin verdigi domain'i karsilastirma icin sadelestir.
func normalizeDomain(d string) string {
	d = strings.TrimSpace(d)
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	d = strings.TrimPrefix(d, "www.")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	return strings.ToLower(d)
}
