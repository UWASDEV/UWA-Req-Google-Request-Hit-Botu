package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// cycleResult — bir worker turunun sonucu. main throttle'li debug yazimi icin
// kullanir: outcome insan-okur ozet (neden HIT yazildi/yazilmadi), html ilgili
// GET govdesi (engel/miss durumlarinda dahi incelenebilsin).
type cycleResult struct {
	outcome string
	html    string
	status  int
}

// reqLine — bir worker turunu gonderilen.txt icin TEK satira ozetler. HIT olsun
// olmasin her cycle (istek) icin cagirilir; boylece gonderilen.txt sadece HIT'leri
// degil, atilan tum istekleri ve sonuclarini gosterir.
func reqLine(workerID int, res cycleResult) string {
	tag := "REQ"
	if strings.HasPrefix(res.outcome, "HIT") {
		tag = "HIT"
	}
	return fmt.Sprintf("%s [%s] W:%d GET:%d html:%dKB q:%q domain:%s -> %s\n",
		time.Now().Format("15:04:05"), tag, workerID, res.status,
		len(res.html)/1024, cfg.Keyword, cfg.Domain, res.outcome)
}

// debug HTML kayit (Debug==true ise)
func dumpDebugHTML(workerID, page int, html string, status int, found bool) {
	if !cfg.Debug {
		return
	}
	_ = os.MkdirAll(debugDir, 0755) // klasor silinmis olabilir; garanti et
	tag := "miss"
	if found {
		tag = "hit"
	}
	name := fmt.Sprintf("w%03d_s%d_%s_%d_%s.html",
		workerID, page, tag, status, time.Now().Format("150405.000"))
	path := filepath.Join(debugDir, name)
	if err := os.WriteFile(path, []byte(html), 0644); err != nil {
		emit(LogMsg{Type: "error", Message: "Hata ayıklama dosyası yazılamadı: " + err.Error()})
	}
}

// writeWorkerDebug — Debug acikken worker basina SON tur sonucunu overwrite yazar
// (spam yok: worker sayisi kadar dosya). Engel/miss/hata durumlarinda bile debug
// ciktisinin GORUNMESINI saglar. main tarafinda throttle edilir.
func writeWorkerDebug(workerID int, res cycleResult) {
	if !cfg.Debug {
		return
	}
	_ = os.MkdirAll(debugDir, 0755)
	// Durum ozeti (kucuk)
	txtPath := filepath.Join(debugDir, fmt.Sprintf("worker_%03d.txt", workerID))
	txt := fmt.Sprintf("worker %d | %s\nsonuc: %s\nGET status: %d | html: %dKB\n",
		workerID, time.Now().Format("2006-01-02 15:04:05"), res.outcome, res.status, len(res.html)/1024)
	if err := os.WriteFile(txtPath, []byte(txt), 0644); err != nil {
		emit(LogMsg{Type: "error", Message: "Hata ayıklama günlüğü yazılamadı: " + err.Error()})
		return
	}
	// Ilgili HTML govdesi varsa overwrite yaz (en fazla 256KB).
	if len(res.html) > 0 {
		body := res.html
		if len(body) > 256*1024 {
			body = body[:256*1024]
		}
		htmlPath := filepath.Join(debugDir, fmt.Sprintf("worker_%03d.html", workerID))
		_ = os.WriteFile(htmlPath, []byte(body), 0644)
	}
}

// doWorkerCycle — tek bir worker turu.
// HIT SISTEMI:
//  1. Profile + Session olustur (random proxy + random cookie)
//  2. Sayfa 1..MaxPage'i tara
//  3. Bulunca: gercek-Chrome davranissal beacon dizisi + form 'a' ping'i SIRALI yayar
//     (emitBeaconSequence), sonra form 'b' wrapper GET (doClick); recordOK + dump
//  4. Bulamayinca recordWarn
//  5. Session.Close()
//
// ONEMLI: recordOK/recordWarn/recordFail sayaclari (Total/OK/Fail/Engel)
// kendisi artirir. Bu yuzden burada ayrica atomic.Add YAPILMAZ (cift sayim olmaz).
func doWorkerCycle(workerID int) cycleResult {
	if stopFlag.Load() {
		return cycleResult{outcome: "stop"}
	}

	prof := pickProfile()

	sess, err := newSessionFn()
	if err != nil {
		recordFail(workerID, "session olusturulamadi: "+err.Error(), 0)
		return cycleResult{outcome: "session hata: " + err.Error()}
	}
	// KAPANIS: closure SART. `defer sess.Close()` yazilirsa Go alici DEGERINI defer aninda
	// baglar; transport-retry `sess`i yeniden atadiginda deferred cagri hala ESKI oturumu kapatir
	// ve YENI oturumun curl_share'i HIC serbest birakilmaz (surec omru boyunca sizinti).
	defer func() { sess.Close() }()

	// Arama terimi oturum-basi %10 IHTIMALLE Turkce-duyarli randomize edilir (her harf rastgele
	// buyuk/kucuk); kalan %90'da KULLANICININ YAZDIGI hal aynen korunur. Google araması
	// case-insensitive -> sonuc her iki durumda da AYNI.
	// Bir oturumun TUM sayfalari ayni casing (kullanici sayfalar arasi yeniden yazmaz).
	// HEDEF: tur basina TEK cekim, newSession()'ten ONCE. Retry oturumu degistirir,
	// HEDEFI DEGISTIRMEZ (aksi halde A'nin SERP'inde B'nin domain'i aranirdi).
	rawKw, target, _ := pickTarget() // tgtIdx KULLANILMAZ (hedef-basina durum yok)
	keyword := maybeRandomizeCase(rawKw)

	// Chrome omnibox impression'i gs_lcrp tasir; tur-basi taze (yalniz page 1'de kullanilir).
	// Safari gs_lcrp gondermez -> "".
	gsLcrp := ""
	if prof.IsChrome {
		gsR := newSimRng(0)
		gsLcrp = gsLcrpForPlatform(prof.Platform, int(gsR.gaussian(600, 4000)), gsR)
	}

	// YALNIZ STANDART SERP 1. SAYFA (analiz/zaman-filtresi/derin-SERP yok). Tek omnibox
	// istegi; referer google ana sayfa. gs_lcrp yalniz page 1'de (buildSearchURLRaw kapiliyor).
	searchURL := buildSearchURLRaw(keyword, prof.SourceID, 1, gsLcrp)
	const referer = "https://www.google.com/"
	status, html, derr := getFn(sess, prof, searchURL, referer)
	if derr != nil {
		// SAYFA-1 TRANSPORT RETRY (tek sefer, farkli proxy) — henuz impression yok, kimlik
		// degistirmek GUVENLI (retryPage1Session).
		if _, rerr := retryPage1Session(workerID, &sess); rerr != nil {
			return cycleResult{outcome: rerr.Error()}
		}
		status, html, derr = getFn(sess, prof, searchURL, referer)
		if derr != nil {
			recordFail(workerID, "GET hata: "+derr.Error(), status)
			return cycleResult{outcome: "GET hata: " + derr.Error(), html: html, status: status}
		}
	}

	// Engel kontrolu (tek sayfa).
	eng := isBlocked(status, html, searchURL)
	if status != 200 {
		// 429 / ratelimit -> SESSIZ. Sayma, log basma.
		if status == 429 || eng == "ratelimit" {
			atomic.AddUint64(&cnt.RateLimit, 1)
			return cycleResult{outcome: fmt.Sprintf("GET:%d ratelimit (sessiz)", status), html: html, status: status}
		}
		if eng != "" {
			recordWarn(workerID, fmt.Sprintf("Engel[%s] html:%dKB", eng, len(html)/1024), status)
			return cycleResult{outcome: fmt.Sprintf("Engel[%s] -> HIT yazilmadi", eng), html: html, status: status}
		}
		recordFail(workerID, fmt.Sprintf("GET status:%d", status), status)
		return cycleResult{outcome: fmt.Sprintf("GET:%d fail -> HIT yazilmadi", status), html: html, status: status}
	}
	if eng != "" {
		// 200 ama HTML ratelimit -> SESSIZ
		if eng == "ratelimit" {
			atomic.AddUint64(&cnt.RateLimit, 1)
			return cycleResult{outcome: "GET:200 ratelimit (sessiz)", html: html, status: status}
		}
		recordWarn(workerID, fmt.Sprintf("Engel[%s] html:%dKB", eng, len(html)/1024), status)
		return cycleResult{outcome: fmt.Sprintf("GET:200 Engel[%s] -> HIT yazilmadi", eng), html: html, status: status}
	}

	// Hedef domain'i 1. sayfada bul (modern JS-SERP: x/net/html anchor tarama)
	htmlSira, link := basFind(html, target, searchURL)
	if htmlSira == 0 || link == nil {
		dumpDebugHTML(workerID, 1, html, status, false)
		recordWarn(workerID, "hedef 1. sayfada bulunamadi", 200)
		return cycleResult{outcome: "hedef 1. sayfada yok -> HIT yazilmadi", html: html, status: status}
	}
	dumpDebugHTML(workerID, 1, html, status, true)

	// Bulundu — modern JS-SERP tiklama modeli:
	//   BEACON DIZISI: gercek-Chrome tiklamadan ONCE davranissal beacon'lar + form 'a'
	//                  ping (asagida emitBeaconSequence; SIRALI, paralel DEGIL).
	//   CLICK (form 'b'): href bir /url? wrapper ise (Google'a tiklama kaydi, GET).
	//   Tiklama sinyali: ct=psnt beacon (ei'den, KOSULSUZ) + opsiyonel ping/wrapper. ping |
	//   wrapper | (dogrudan-href + ct=psnt beacon garantisi, asagidaki guard). Ayni curl_share.
	gercekSira := htmlSira // sayfa 1 -> offset yok
	needClick := isWrapperHref(link.Href)
	needPing := link.Ping != ""

	var clickStatus, pingStatus int

	// HIT'te gercek-Chrome BEHAVIORAL BEACON DIZISI (CSI timing + chip impression +
	// mouse/scroll me= log + viewport + consent + bgasy) + ping:click (form 'a'). Gercek
	// Chrome tiklamadan ONCE bu dwell/interaction hikayesini yayar. ei served HTML'den —
	// ei yoksa beacon ATLANIR, mevcut ping'e duser. TUM istekler s.Share ile SERP GET ile
	// AYNI cikis IP.
	pingURL := ""
	if needPing {
		pingURL = link.Ping
	}
	// Request modu: bastirma YOK, elapsed 0 (offsetler zaten zaman cizgisi), sink YOK.
	ps, beaconsRan, pingErr := emitBeaconSequenceFn(sess, prof, searchURL, link.Target, html, pingURL, nil, 0, nil)
	if beaconsRan {
		if pingErr != nil { // ping (click sinyali) transport hatasi -> HIT basarisiz
			recordFail(workerID, "PING hata: "+pingErr.Error(), status)
			return cycleResult{outcome: "PING hata: " + pingErr.Error(), html: html, status: status}
		}
		pingStatus = ps // form 'a' ping beacon-dizisi icinde atildi (ei vardi)
	} else if needPing {
		// Fallback (ei yok, nadir): behavioral-siz mevcut ping.
		p2, _, perr := doPing(sess, prof, link.Ping, searchURL, link.Target)
		if perr != nil {
			recordFail(workerID, "PING hata: "+perr.Error(), status)
			return cycleResult{outcome: "PING hata: " + perr.Error(), html: html, status: status}
		}
		pingStatus = p2
	}
	// form 'b' wrapper GET (tiklama kaydi; beacon'lardan SONRA, ayni cikis IP).
	// landing = hedefin DERIN inis URL'i (ziyaret icin): wrapper'da Google'in 302 Location'i
	// (yeni /goto biciminde hedefin adresi YALNIZ burada), dogrudan-href'te href'in kendisi.
	landing := ""
	if needClick {
		st, loc, _, e := doClickLoc(sess, prof, link.Href, searchURL)
		if e != nil {
			recordFail(workerID, "CLICK hata: "+e.Error(), status)
			return cycleResult{outcome: "CLICK hata: " + e.Error(), html: html, status: status}
		}
		clickStatus = st
		landing = loc
	} else {
		landing = link.Href // dogrudan-href organik sonuc: href zaten derin inis
	}

	// Dogrudan-href sonuc (ne wrapper-click ne ping): tek tiklama sinyali ct=psnt beacon
	// dizisidir. ei yoksa (beaconsRan=false) hicbir sinyal uretilemedi -> HIT tamamlanamaz
	// (disiplin: basari taklit etme). PING/CLICK-hata gibi recordFail+return.
	// Yalniz dogrudan-href'te tetiklenir; ping/wrapper yollarinda needPing/needClick true.
	if !beaconsRan && !needClick && !needPing {
		recordFail(workerID, "dogrudan-href sonuc ama ei yok: tiklama sinyali uretilemedi", status)
		return cycleResult{outcome: "dogrudan-href ei-siz -> HIT yazilmadi", html: html, status: status}
	}

	// --- HEDEF ZIYARETI (best-effort; Google tiklama atfinin DISINDA; HIT'i ETKILEMEZ) ---------
	// Tiklama Google'a /goto GET + ping ile ZATEN kaydedildi (yukarida). Burada gercek inis sayfasi
	// bir navigasyon gibi getirilir (visitTargetH2: H2/H1.1, cross-site basliklar, hedefin kendi
	// yonlendirmeleri izlenir, ayni oturum). Hata/zaman-asimi YUTULUR -> tur yine HIT. Inis bos
	// (302 Location gelmedi) ya da google ise atlanir. JS CALISTIRILMAZ: ziyaret hedefin sunucu/
	// erisim kaydina duser ama istemci-tarafi analitigine (GA/GTM) DUSMEZ.
	visitStatus := 0
	if visitEnabled() && strings.HasPrefix(landing, "http") && !isGoogleDomain(landing) {
		visitStatus, _ = visitTargetH2(sess, prof, landing, buildVisitHeaders(sess, prof, landing))
	}

	// Basari — sayaclar + emit. deviceLabel platform/engine (+ Android model).
	deviceLabel := prof.UATipi()
	if prof.Model.Model != "" {
		deviceLabel += " " + prof.Model.Model
	}
	recordOK(workerID, gercekSira, 1, link.Domain, deviceLabel, status, clickStatus, pingStatus, link.RankTrusted)

	// Dosya dump'i YOK (yalniz UI gostergeleri). recordOK zaten UI'a "hit" emit etti.
	return cycleResult{
		outcome: fmt.Sprintf("HIT yazildi s:1 gercekSira:%d click:%d ping:%d visit:%d", gercekSira, clickStatus, pingStatus, visitStatus),
		html:    html,
		status:  status,
	}
}

// visitEnabled — hedef ziyareti ACIK mi (varsayilan ACIK). Env kill-switch:
// UWA_TARGET_VISIT = 0|off|false|no -> KAPALI (ziyaret hic yapilmaz; tur yine HIT). Config'e
// alan EKLENMEZ (sifir-deger bool "varsayilan acik" veremezdi).
func visitEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("UWA_TARGET_VISIT"))) {
	case "0", "off", "false", "no":
		return false
	}
	return true
}

// --- SAYFA-1 TRANSPORT RETRY ---
//
// Neden var: transport hatalari YUKE degil, o an bozuk BIRKAC PORTA baglanmaya baglidir.
// Port->IP bagi zamanla dondugu icin STATIK port elemesi YANLIS olurdu; dinamik cozum:
// farkli bir proxy ile TEK yeniden deneme.
//
// KAPSAM: yalniz SAYFA-1 SERP GET'i, yalniz TRANSPORT hatasi (err != nil), yalniz BIR kez.
// Derin sayfalarda YAPILMAZ (tur-ici tek cikis IP degismezi).

// getFn / newSessionFn — test seam'leri. Prod'da gercek fonksiyonlara isaret ederler; testler
// sahte ile degistirir. newSessionFn SART: retry sonrasi ILK *Session doWorkerCycle disindan
// erisilemez hale gelir.
var (
	getFn        = doGet
	newSessionFn = newSession
)

// retryPage1Session — basarisiz oturumu KAPATIR ve yerine tazesini koyar (yeni rastgele proxy).
//
// SIZINTI: kapanis `defer func(){ sess.Close() }()` (closure) OLMALI — aksi halde deferred cagri
// eski oturuma baglanir ve buradaki yeni oturumun curl_share'i hic serbest birakilmaz. Ayrica
// basarisiz oturum BURADA acikca kapatilir (deferred cagri artik yalnizca sonuncuyu kapatacak).
// Session.Close() `closed` CAS ile TAM BIR KEZ kosar (session.go), yani hata dalindaki
// cift-kapama guvenlidir.
//
// recordFail 1. denemede CAGRILMAZ: logger.go recordFail hem cnt.Total hem cnt.Fail artirip UI'a
// "fail" event'i yolluyor -> sarmalanirsa Total cift sayilir ve hayalet basarisizlik gorunur.
func retryPage1Session(workerID int, sess **Session) (*Session, error) {
	atomic.AddUint64(&cnt.Retry, 1) // sessiz say (cnt.RateLimit disiplini)
	(*sess).Close()                 // basarisiz oturumun share'ini HEMEN birak
	ns, err := newSessionFn()
	if err != nil {
		recordFail(workerID, "session olusturulamadi (retry): "+err.Error(), 0)
		return nil, fmt.Errorf("retry session hata: %s", err.Error())
	}
	*sess = ns
	return ns, nil
}
