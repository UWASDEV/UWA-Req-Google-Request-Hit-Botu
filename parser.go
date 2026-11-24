package main

import (
	"net/url"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"
)

// reURLParam — /url? | /goto.php? wrapper icindeki hedefi cikarir: q | url | u
// (/url? genelde q=/url=, goto.php url=/u=). aclk (adurl=) organicDest'te elenir ->
// dahil edilmez. Google /url? standardinda q/url once gelir (leftmost-match dogru).
var reURLParam = regexp.MustCompile(`[?&](?:q|url|u)=([^&]+)`)

// FoundLink — SERP'te eslesen organik sonucun bilgisi (modern JS-SERP).
type FoundLink struct {
	// RankTrusted — sira sayimi guvenilir mi (OrganicTarget ok). false ise ornek
	// SIRA ISTATISTIGINE girmez; hit ve tiklama normal kaydedilir. Imza degistirmemek icin
	// burada tasinir.
	RankTrusted bool
	// Target — NAVIGASYON hedefi = Ping-To.
	//   ESKI bicim: de-redirect edilmis MUTLAK adres.
	//   YENI bicim: MUTLAKLASTIRILMIS /goto?url=<token> — cunku tarayicinin GERCEKTEN
	//   gezindigi adres odur; gorunen KOK'u "sonucun hedefi" diye yazmak UYDURMA olurdu
	//   (Google derin sonucun adresini HTML'e HIC yazmiyor).
	Target string
	// Shown — ESLESME + RAPORLAMA kaynagi. Eski bicim: Target ile AYNI.
	//   Yeni bicim: anchor icindeki gorunen KOK URL (AnchorShownURL).
	Shown  string
	Href   string // anchor href (mutlak): /url? wrapper veya direkt dest
	Ping   string // anchor ping attribute (mutlak) veya "" (yoksa)
	Domain string // hedef host (lowercased, www-stripped)
}

// basFind — modern JS-SERP HTML'inde hedef domain'in ILK ORGANIK SONUCUNU bul ve tiklanacak
// anchor'i sec. golang.org/x/net/html ile <a> elemanlarini belge sirasiyla gezer; organik aday =
// (ping attr VAR) veya (href /url? wrapper) ya da dogrudan-href + sonuc isareti (anchorDest).
// Sekme/cip/nav linkleri (relative /search, ping/wrapper yok) elenir; /aclk? reklamlari sayilmaz.
// TIKLAMA HEDEFI: arama hedefin ILK organik biriminde yapilir (OrganicTarget) — hedef once
// reklamda / yerel pakette / modul kartinda gorunse de o birimdeki ilk aday tiklanir; hedefin
// organik birimi yoksa (yalniz reklam / yerel paket / modul) (0, nil): "hedef yok". Organik yapi
// guvenilmezse belge sirasi secimi, reklam haric (IsAdAnchor); sira = benzersiz aday sayaci
// (guvensiz; reklam bu yolda aday degildir, sayilmaz).
func basFind(htmlStr string, targetDomain string, serpURL string) (rank int, link *FoundLink) {
	target := normalizeDomain(targetDomain)
	if target == "" {
		return 0, nil
	}
	doc, err := xhtml.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return 0, nil
	}

	// Eslesme kurali aday secimiyle AYNI (anchorDest + domainMatch); iki yol ayrisamaz. Reklam
	// isaretli baglanti (IsAdAnchor) hedefin organik eslesmesi SAYILMAZ: birim, hedefin reklam
	// olmayan baglantisini tasiyan ilk sayilan bloktur (sayilan blogun baglantilari isaret bakimindan
	// tekduzedir; birim icinde ayrica suzgec gerekmez).
	sameTarget := func(a *xhtml.Node) bool {
		c, d, _, _, _ := anchorDest(a)
		h := hostOf(d)
		return c && h != "" && domainMatch(h, target) && !IsAdAnchor(a)
	}
	unit, unitRank, structOK := OrganicTarget(doc, sameTarget)
	if structOK && unit == nil {
		return 0, nil
	}
	scope := doc
	if structOK {
		scope = unit
	}

	seen := map[string]bool{}
	idx := 0
	var found *FoundLink
	var foundRank int

	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if found != nil {
			return
		}
		if n.Type == xhtml.ElementNode && n.Data == "a" {
			if cand, dest, href, ping, dataSB := anchorDest(n); cand && !seen[dest] && (structOK || !IsAdAnchor(n)) {
				seen[dest] = true
				idx++
				dom := hostOf(dest)
				if dom != "" && domainMatch(dom, target) {
					// Tiklama wrapper'i: href zaten wrapper ise href; degilse (ping yok +
					// href direkt) data-sb wrapper (macOS Safari SERP). Android/iOS ping
					// senaryosunda clickHref=href (data-sb kullanilmaz -> davranis korunur).
					clickHref := href
					if ping == "" && !isWrapperHref(href) && isWrapperHref(dataSB) {
						clickHref = dataSB
					}
					// Target/Shown AYRIMI: opak bicimde tarayicinin GERCEKTEN
					// gezindigi adres /goto sarmalayicisidir; gorunen kok yalnizca ESLESME
					// ve raporlama kaynagidir. Eski bicimde ikisi AYNI kalir.
					// Target = GEZINILEN URL = Ping-To. Chrome Ping-To'ya HER ZAMAN anchor'in
					// COZULMUS HREF'ini yazar — sarmalayici href'te de sarmalayicinin
					// KENDISINI, cozulmus hedefi DEGIL:
					//   <a href="/goto?url=T" ping="..."> -> ping-to: <origin>/goto?url=T
					//   <a href="/dest/p"     ping="..."> -> ping-to: <origin>/dest/p
					// Bu yuzden kural YAPISAL: Target := absHref, bicimden BAGIMSIZ.
					absHref := absURL(clickHref, serpURL)
					found = &FoundLink{
						Target: absHref,
						Shown:  dest,
						Href:   absHref,
						Ping:   absURL(ping, serpURL),
						Domain: dom,
					}
					// SIRA — ortak cekirdek (browser/rank.go): organik SONUC BLOKLARI sayilir,
					// reklam/PAA/MODUL elenir, sitelink'ler ebeveyn blokta kalir. Sira, TIKLANAN
					// anchor'in birimi = hedefin sayfadaki ILK organik sonuc birimidir. Yapi
					// guvenilmezse (secici kaymasi, bant asimi, cokmus blok, varlik paneli sargisinda sekme
					// disi sonuc) aday sayaci `idx` kullanilir (guvensiz, bilgi amacli). Reklam bu yolda aday
					// DEGILDIR, sayilmaz: sayac reklamlari da sayan bugunku sayactan kucuk olabilir (bulucunun
					// h3Rank'i reklamin h3'unu sayar; iki modun bilgi amacli sirasi ayrisabilir). 0 ASLA
					// donmez, cunku worker.go htmlSira==0'i MISS sayiyor.
					if structOK {
						foundRank = unitRank
						found.RankTrusted = true
					} else {
						foundRank = idx
					}
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
			if found != nil {
				return
			}
		}
	}
	walk(scope)
	if found != nil {
		return foundRank, found
	}
	return 0, nil
}

// anchorDest — basFind'in TEK aday kurali: anchor organik aday mi, de-redirect edilmis
// hedef ve tiklama icin gereken ham nitelikler. Aday secimi ve sira eslesmesi (OrganicTarget)
// BUNU kullanir; iki yol ayrisamaz.
func anchorDest(n *xhtml.Node) (cand bool, dest, href, ping, dataSB string) {
	ved := ""
	for _, a := range n.Attr {
		switch a.Key {
		case "href":
			if href == "" {
				href = a.Val
			}
		case "data-href", "data-url":
			if href == "" {
				href = a.Val
			}
		case "ping":
			ping = a.Val
		case "data-sb":
			// macOS Safari SERP surumu: href direkt dest, ping YOK, tiklama /url?
			// wrapper'i data-sb attribute'unda. Click kaynagi.
			if dataSB == "" {
				dataSB = a.Val
			}
		case "data-ved":
			ved = a.Val
		}
	}
	// resultSignal — anchor GERCEK organik sonuc mu (dogrudan-href kabulu icin gate):
	// data-ved (Google izlenen-sonuc isareti) veya alt-agacta <h3> (sonuc basligi).
	// Nav/cip/relative iC-linkleri (data-ved'siz + h3'suz) dogrudan-href dalindan elenir.
	resultSignal := ved != "" || nodeHasH3(n)
	// shownURL — YENI BICIMIN tek makine-okunur hedef sinyali: anchor ICINDEKI
	// gorunen KOK URL. Eski bicimde kullanilmaz (opak dal tetiklenmez).
	shownURL := AnchorShownURL(n)
	cand, dest = organicDest(href, ping, dataSB, resultSignal, shownURL)
	return cand, dest, href, ping, dataSB
}

// nodeHasH3 — anchor alt-agacinda <h3> (organik sonuc basligi) var mi. Dogrudan-href
// (ping/wrapper'siz) sonucu nav/cip/relative iC-linkten ayirmak icin resultSignal yedegi
// (data-ved yoksa yapisal kanit).
func nodeHasH3(n *xhtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == xhtml.ElementNode && c.Data == "h3" {
			return true
		}
		if nodeHasH3(c) {
			return true
		}
	}
	return false
}

// organicDest — anchor organik aday mi ve de-redirect edilmis hedefi.
// Aday kurali (device/browser SERP surumune gore): (a) ping attr VAR (Android/iOS/Windows
// Chrome form 'a'), (b) href /url?|/goto.php? wrapper (form 'b'), veya (c) href direkt dest
// + data-sb /url? wrapper (macOS Safari SERP: ping YOK, click wrapper data-sb'de).
// /aclk? reklam ve google-internal haric; dest mutlak http(s) + non-google olmali.
func organicDest(href, ping, dataSB string, resultSignal bool, shownURL string) (candidate bool, dest string) {
	if href == "" || strings.Contains(href, "google.com/search") {
		return false, ""
	}
	// Reklam (/aclk?) sayilmaz — href uzerinde kontrol.
	if strings.HasPrefix(href, "/aclk?") || strings.Contains(href, "/aclk?") {
		return false, ""
	}
	hrefWrapper := isWrapperHref(href)
	sbWrapper := isWrapperHref(dataSB)
	// Dogrudan-href organik sonuc: href mutlak http(s) dest (wrapper DEGIL) + resultSignal
	// (data-ved|h3). Modern SERP tiklama-tracking'i jsaction'a tasidi -> ping/wrapper YOK;
	// tiklama sinyalini beacon dizisi (ct=psnt, ei'den) uretir (worker + beaconplan). relative
	// iC-linkler (http-prefix yok) elenir -> data-ved'li nav/cip yanlis-tiklama olmaz.
	directHref := strings.HasPrefix(href, "http") && !hrefWrapper
	directOK := resultSignal && directHref
	// Aday: ping VAR | href-wrapper | data-sb-wrapper | dogrudan-href-organik. Hicbiri yoksa miss.
	if ping == "" && !hrefWrapper && !sbWrapper && !directOK {
		return false, ""
	}
	dest = href
	switch {
	case IsOpaqueWrapper(href):
		// YENI BICIM: hedef href'te YOK, gorunen URL'den gelir. GUARD BURADA:
		// deRedirectParam CAGRILMAZ — cagrilsaydi opak token'i "adres" sanardi.
		// Bu dal hrefWrapper'dan ONCE gelmek ZORUNDA (isWrapperHref artik /goto?'ya da
		// true donuyor); arkaya alinsa opak sarmalayici eski dala duserdi.
		dest = shownURL
	case hrefWrapper:
		dest = deRedirectParam(href) // form 'b': href wrapper'dan hedef cikar — DEGISMEDI
	case sbWrapper && !strings.HasPrefix(dest, "http"):
		// href mutlak dest degilse (nadir) data-sb'den cikar; macOS'ta href zaten mutlak
		// dest -> bu dal atlanir, dest=href kalir (data-sb yalniz click wrapper'i).
		dest = deRedirectParam(dataSB)
	}
	if !strings.HasPrefix(dest, "http://") && !strings.HasPrefix(dest, "https://") {
		return false, ""
	}
	if isGoogleDomain(dest) {
		return false, ""
	}
	return true, dest
}

// deRedirectParam — /url?|/goto.php?|/aclk? wrapper'dan hedef URL'i cikarir (q|url|u|adurl).
func deRedirectParam(wrapper string) string {
	if m := reURLParam.FindStringSubmatch(wrapper); len(m) >= 2 {
		if u, err := url.QueryUnescape(m[1]); err == nil {
			return u
		}
		return m[1]
	}
	return wrapper
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(u.Host, "www."))
}

// domainMatch — tam eslesme veya iki yonlu alt-domain (www-insensitive, referans isSameDomain).
func domainMatch(dom, target string) bool {
	return dom == target || strings.HasSuffix(dom, "."+target) || strings.HasSuffix(target, "."+dom)
}

// absURL — ref'i base'e gore mutlaklastir (ping/href icin).
func absURL(ref, base string) string {
	if ref == "" {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

func isGoogleDomain(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	// Hostname(): PORT'u ayirir -> "google.com:443" de Google sayilir.
	h := strings.ToLower(u.Hostname())
	if h == "youtube.com" || strings.HasSuffix(h, ".youtube.com") ||
		h == "googleusercontent.com" || strings.HasSuffix(h, ".googleusercontent.com") {
		return true
	}
	// GOOGLE'IN KENDI ALAN ADLARI — ccTLD'ler DAHIL (google.com.tr, google.de, google.co.uk).
	// data-ved TASIYAN bir ccTLD linki organik sonuc sanilir, SIRAYI kaydirir, hatta hedef gibi
	// TIKLANIRDI.
	//
	// ⚠ ETIKET TARAMASI YAZILMAZ ("herhangi bir etiket == google"): o kalip
	// google.evil.com'u da Google sanar ve MESRU bir organik sonucu ELER. Kayitli alan
	// (eTLD+1) uzerinden bakmak kesindir: google.evil.com -> evil.com (Google DEGIL),
	// www.google.com.tr -> google.com.tr (Google).
	return strings.HasPrefix(registrableDomain(h), "google.")
}

// isBlocked — SERP cekilemediginde sebebi etiketler. NOT: JS-SERP normal olarak
// "enable javascript" noscript metni icerir; bu yuzden js/js-reload BLOK sinyalleri
// KALDIRILDI (false-positive verirdi). Gercek bloklar korunur.
func isBlocked(status int, htmlStr, finalURL string) string {
	if status == 429 {
		return "ratelimit"
	}
	if status == 403 {
		return "forbidden"
	}
	if status == 503 {
		return "unavailable"
	}
	if status >= 500 {
		return "5xx"
	}
	if strings.Contains(finalURL, "/sorry/") {
		return "sorry"
	}
	if strings.Contains(finalURL, "consent.google.com") {
		return "consent"
	}
	// SG_REL soft-block: Google supheli trafikte 200 status + buyuk HTML doner ama
	// organik sonuc YOK — yerine gizli "Google Arama'ya erisme sorunu yasiyorsaniz
	// burayi tiklayin" reload sayfasi (emsg=SG_REL). isBlocked bunu KACIRIRDI (basFind
	// bulamaz -> yanlis "miss" sayilirdi). Dilden bagimsiz kesin imza: reload linkindeki
	// emsg=SG_REL query param'i.
	if strings.Contains(htmlStr, "emsg=SG_REL") {
		return "softblock"
	}
	if len(htmlStr) < 5000 {
		return "kucuk"
	}
	lower := strings.ToLower(htmlStr)
	if strings.Contains(lower, "g-recaptcha") || strings.Contains(lower, "recaptcha/api") {
		return "captcha"
	}
	// NOT: "/sorry/index" ve "consent.google.com" HTML-body kontrolleri KALDIRILDI —
	// normal SERP footer'inda bu linkler HER ZAMAN bulunur (false-positive "sorry").
	// Gercek blok sinyali "unusual traffic" metnidir (normal SERP'te GECMEZ).
	if strings.Contains(lower, "unusual traffic") || strings.Contains(lower, "alisilmadik trafik") ||
		strings.Contains(lower, "detected unusual") {
		return "sorry"
	}
	if strings.Contains(lower, "please enable cookies") || strings.Contains(lower, "cerezleri etkinle") {
		return "cookies"
	}
	return ""
}
