package main

import (
	"regexp"
	"time"
)

// beacons.go — behavioral beacon header'lari + sirali RE-SYNC emit (hedef-offset'e-kadar-uyu;
// dwell SIKISTIRILMIS -> oturum hizli, TUM sinyaller korunur). Gercek Chrome'un tiklama-oncesi
// dwell/interaction hikayesini (CSI timing + chip impression + mouse/scroll me= log + viewport +
// consent + bgasy) tel uzerine uretir, sonra ping:click.
// TUM istekler s.Share ile AYNI cikis IP (SERP impression == click IP; attribution).

var reZx = regexp.MustCompile(`zx=\d+`)

// stampZxNow — gonderim aninda zx= cache-buster'i tazele (plan-olusturma ile emit arasi
// delay -> bayat zx; gercek tarayici her beacon'a taze zx damgalar).
func stampZxNow(u string) string {
	return reZx.ReplaceAllString(u, "zx="+freshZx())
}

// buildBeaconHeaders — gen_204/client_204/async GET header'lari (REDUCED set).
// gen_204/client_204 Referer=SERP-origin (meta-referrer origin) VAR; no-cors/empty;
// NO upgrade-insecure-requests/sec-fetch-user; priority u=4,i (Chrome). Chrome CH set;
// Safari CH yok (buildClientHints nil).
func buildBeaconHeaders(s *Session, p Profile, reqURL string) []string {
	var h []string
	h = append(h, buildClientHints(p)...)
	h = append(h,
		"accept: */*",
		"accept-language: "+chromeAcceptLanguage(),
		"referer: https://www.google.com/",
		"sec-fetch-site: same-origin",
		"sec-fetch-mode: no-cors",
		"sec-fetch-dest: empty",
		// impersonate DLL navigasyon-default'u sec-fetch-user/upgrade-insecure-requests
		// EKLER; gercek Chrome no-cors telemetri fetch'inde ikisi de YOK -> "Header;"
		// idiom'uyla kaldirilir (buildPingHeaders ile ayni).
		"sec-fetch-user;",
		"upgrade-insecure-requests;",
	)
	if p.IsChrome {
		h = append(h, "priority: u=4, i")
	}
	// Cookie: bu istegin URL'ine gore jar'dan (per-path + oturum-ici canli Set-Cookie). Konum
	// KORUNUR (son; psnt'te origin/content-type bundan SONRA eklenir -> sira degismez).
	if ch := s.cookieHeaderFor(reqURL); ch != "" {
		h = append(h, "cookie: "+ch)
	}
	return h
}

// buildSendBeaconHeaders — gen_204 POST (sendBeacon-parity) header'lari (ct=slh tiklama-
// navigasyon logu; generic). buildBeaconHeaders tabani + iki EK:
//   - origin: same-origin non-GET istek Origin tasir (Fetch POST'a ekler; buildPingHeaders
//     click.go ile ayni; GET-odakli buildBeaconHeaders'ta YOK).
//   - content-type: libcurl POST default'u application/x-www-form-urlencoded'i EZMEK ZORUNLU;
//     deger text/plain (sendBeacon-parity).
//
// Body BOS (URL-only beacon; curlDo isPost + bos body -> Content-Length: 0).
func buildSendBeaconHeaders(s *Session, p Profile, reqURL string) []string {
	h := buildBeaconHeaders(s, p, reqURL)
	h = append(h,
		"origin: https://www.google.com",
		"content-type: text/plain;charset=UTF-8",
	)
	return h
}

// emitBeaconSequence — HIT'te gercek-Chrome beacon dizisini sirali+zamanli gonderir.
// html: served SERP (ei extract); pingURL: anchor ping attr (form 'a'; "" -> ping adimi
// yok, form 'b' doClick ayri); serpURL/dest: ping-from/ping-to. ei yoksa (nadir) beacon
// ATLANIR (return 0,false,nil -> cagiran mevcut ping/click'e duser). Donen: ping status,
// beacon-dizisi-calisti mi, ping TRANSPORT hatasi (GET beacon'lar fire-and-forget/yutulur;
// ama ping 2xx = HIT-basari kriteri -> ping hatasi cagirana propagate edilir).
// emittedBeacon — GONDERILEN (denenen degil) her beacon'in kaydi. Browser modunun HIT
// muhasebesi bunu okur; request modu sink=nil gecer.
type emittedBeacon struct {
	// label — adimin plan etiketi. ei-siz fallback DE "ping:click" yazar.
	label string
	// url — stampZxNow'DAN SONRAKI dizge, yani GERCEKTEN GONDERILEN baytlar. step.url DEGIL:
	//       zx iki kez yaziliyor (beaconplan freshZx = plan kurulum ani; stampZxNow = gonderim
	//       ani).
	url string
	// status — HTTP statusu; 0 = transport hatasi.
	status int
	// at — curlDo'DAN ONCE, istegin baslatildigi an (url ile AYNI ani anlatir). Cevrimdisi
	//      ayirt edilemez (anlik donus) ama canli kosumda once/sonra bir tam RTT fark eder.
	at time.Time
}

// emitBeaconSequenceFn — TEST DIKISI. worker.go (request) VE browser_run.go (browser) cagri
// yerlerinin IKISI de buradan gecer.
var emitBeaconSequenceFn = emitBeaconSequence

// suppress: bastirilacak etiketler (browser modu). elapsedMs: SERP cekiminden bu ana kadar
// gercekten gecen sure (me= hizalamasi). sink: gonderilen beacon kayitlari (nil = kayit yok).
// Request modu ucunu de sifir/nil gecer -> bugunku davranis.
func emitBeaconSequence(s *Session, p Profile, serpURL, dest, html, pingURL string,
	suppress map[string]bool, elapsedMs int64, sink *[]emittedBeacon) (int, bool, error) {
	r := newSimRng(0) // taze seed (oturum-benzersiz davranis)
	tok := mintTokens(html, r)
	if tok.ei == "" {
		return 0, false, nil // ei yok -> beacon atla (graceful degrade)
	}
	bp := buildBehavior(p, r)
	steps, rebaseMs := buildBeaconPlan(bp, tok, r, p.IsChrome, pingURL, suppress, elapsedMs)

	pingStatus := 0
	var pingErr error
	seqStart := time.Now()
	for _, step := range steps {
		if stopFlag.Load() {
			break
		}
		// Re-sync: hedef MUTLAK offset'e kadar uyu (fixed-gap DEGIL). RTT'yi absorbe eder
		// (gap>RTT'de) + me= baseTs=queryStartMs+offset ile wall-clock tutarli -> gelecek-
		// tarihli event YOK. Ag yavassa (gap<RTT) wait<=0 -> back-to-back (ag-tabani; me=
		// yine gecmis-tarihli, guvenli).
		// rebaseMs, plan'in ilk adimi bastirildiginda olusan olu on-bolumu siler. Kosulu
		// BURADA YENIDEN TURETMEYIZ: tek dogruluk kaynagi buildBeaconPlan'in donusudur.
		if wait := int64(step.offsetMs-rebaseMs) - time.Since(seqStart).Milliseconds(); wait > 0 {
			time.Sleep(time.Duration(wait) * time.Millisecond)
		}
		u := stampZxNow(step.url)
		startedAt := time.Now() // curlDo'dan ONCE (emittedBeacon.at sozlesmesi)
		emit := func(status int) {
			if sink != nil {
				*sink = append(*sink, emittedBeacon{label: step.label, url: u, status: status, at: startedAt})
			}
		}
		switch step.kind {
		case beaconPing:
			resp, err := curlDo(curlReq{
				url: u, proxy: s.Proxy, impersonate: p.Target, uaOverride: p.UAOverride,
				acceptEnc: p.AcceptEnc, headers: buildPingHeaders(s, p, u, serpURL, dest),
				body: []byte("PING"), isPost: true, followRedirect: false, timeoutMs: 30000, share: s.Share,
			})
			if err != nil {
				pingErr = err // click sinyali transport hatasi -> HIT'i basarisiz say (M2)
				emit(0)
			} else {
				pingStatus = resp.status
				s.ingestSetCookies(u, resp.setCookies) // gercek tarayici: yanit Set-Cookie -> jar
				emit(resp.status)
			}
		case beaconPost:
			// D (ct=slh) tiklama-navigasyon logu: gen_204 POST (sendBeacon-parity). FIRE-AND-
			// FORGET (ping'den FARKLI: hata HIT'i basarisiz YAPMAZ). Bos body (URL-only beacon).
			// switch (else-fallthrough DEGIL) -> beaconPost sessizce GET'e dusmez.
			resp, _ := curlDo(curlReq{
				url: u, proxy: s.Proxy, impersonate: p.Target, uaOverride: p.UAOverride,
				acceptEnc: p.AcceptEnc, headers: buildSendBeaconHeaders(s, p, u),
				isPost: true, followRedirect: false, timeoutMs: 15000, share: s.Share,
			})
			s.ingestSetCookies(u, resp.setCookies) // hata -> resp bos -> ingest no-op
			emit(resp.status)                      // hata -> resp.status 0
		default: // beaconGET
			// Fire-and-forget: GET beacon hatasi yutulur (204/200 beklenir; telemetri).
			resp, _ := curlDo(curlReq{
				url: u, proxy: s.Proxy, impersonate: p.Target, uaOverride: p.UAOverride,
				acceptEnc: p.AcceptEnc, headers: buildBeaconHeaders(s, p, u),
				isPost: false, followRedirect: false, timeoutMs: 15000, share: s.Share,
			})
			s.ingestSetCookies(u, resp.setCookies) // hata -> resp bos -> ingest no-op
			emit(resp.status)                      // hata -> resp.status 0
		}
	}
	return pingStatus, true, pingErr
}
