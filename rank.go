package main

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

// rank.go — ORTAK SIRA CEKIRDEGI. Hem browser modu (dom_target.go) hem request modu
// (parser.go, main paketi) BU fonksiyonu cagirir; iki paralel sayim kacinilmaz olarak
// ayrisirdi.
//
// Insanin SERP'te saydigi sirayi verir: reklam, "Bunlar da soruluyor" (PAA) ve SERP
// MODULLERI (Haberler, Videolar, Yerler, Gorseller, Tarifler, AI Ozeti, varlik paneli —
// blockIsModule) SAYILMAZ; sitelink'ler ait olduklari SONUC BLOGU icinde kalir, ayri sira
// almaz. Sira, hedef sitenin sayfadaki ILK organik sonuc blogundan gelir; TIKLAMA da AYNI
// birimden yapilir (OrganicTarget).
//
// Sayim birimi ANCHOR DEGIL, SONUC BLOGUDUR (.MjjYud): data-hveid blok isareti OLMAZ (ic ice
// gecer), .MjjYud ic ice gecmez. Ham .MjjYud + "en az 1 dis host" filtresi + modul elemesi
// (blockIsModule) kullanilir.
//
// ISTISNA — VARLIK PANELI BUTUN-SAYFA DUZENI (#kp-wp-tab-overview; spor kulubu SERP'leri):
// orada TEK bir .MjjYud paneli VE tum organik sonuclari sarar. Birim, panelin "Genel bakis"
// sekmesinin DOGRUDAN COCUGUDUR (collectRankUnits).

const rankBlockClass = "MjjYud"

// rankMaxBlocks — sayilan blok bu sayiyi asarsa sayim GUVENILMEZ sayilir (ust band;
// host filtresi bozulursa blok sayisi firlar). ALT SINIR YOKTUR: nis anahtar kelime ve kisa
// sonuc kumesinin son sayfasi mesru olarak 1-2 blok dondurur; onlari guvensiz saymak
// "En iyi sira"yi tam da dusuk hacimli sorgularda sonsuza dek bos birakirdi. Yalniz SIFIR
// blok guvensizdir.
const rankMaxBlocks = 15

// isGoogleProperty — SAYIMA OZEL Google-mulku testi. parser.go'daki isGoogleDomain'den ayri
// tutulur: isGoogleDomain'in cagiranlari navigasyon yolundadir ve onu genisletmek motoru
// bugun reddettigi google.com -> google.com.tr hop'larini takip etmeye baslatirdi.
// isGoogleProperty, isGoogleDomain'in SUPERKUMESIDIR.
func isGoogleProperty(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "" {
		return false
	}
	for _, base := range []string{
		"youtube.com", "googleusercontent.com", "goo.gl",
		"gstatic.com", "googleapis.com", "youtu.be",
	} {
		if h == base || strings.HasSuffix(h, "."+base) {
			return true
		}
	}
	// GOOGLE'IN KENDI ALAN ADLARI (google.com, google.com.tr, google.de, google.co.uk...).
	// ⚠ ESKI KALIP "herhangi bir etiket == google" IDI ve google.evil.com'u da Google
	// sayardi — MESRU bir sonucun blogunu sayimdan DUSURURDU. Kayitli alan (eTLD+1)
	// uzerinden bakmak kesin: google.evil.com -> evil.com (Google DEGIL).
	reg, err := publicsuffix.EffectiveTLDPlusOne(h)
	if err != nil {
		return false
	}
	return strings.HasPrefix(reg, "google.")
}

// blockIsAd — blok bir reklam mi. Uc isaret (herhangi biri yeter):
//   - anchor href'inde /aclk?.
//   - data-text-ad niteligi (Google metin reklami isareti).
//   - reklam bolgesi: blok id="tads" | "tadsb" | "bottomads" ogesini iceriyor.
//
// Son iki isaret GEREKLI cunku bazi reklam bloklarinda /aclk? HICBIR href'te yok (href /goto?
// ya da dogrudan site adresi; /aclk? yalniz data-rw niteliginde).
func blockIsAd(n *html.Node) bool {
	found := false
	walkElems(n, func(e *html.Node) bool {
		if e.Data == "a" && strings.Contains(rawAnchorHref(e), "/aclk?") {
			found = true
			return false
		}
		if _, ok := attrOf(e, "data-text-ad"); ok {
			found = true
			return false
		}
		if id, _ := attrOf(e, "id"); id == "tads" || id == "tadsb" || id == "bottomads" {
			found = true
			return false
		}
		return true
	})
	return found
}

// blockIsPAA — "Bunlar da soruluyor" blogu. SAVUNMA AMAÇLI: pratikte 0 blok dusurur cunku
// PAA'yi saran .MjjYud'un zaten dis hostu yok ve host filtresi onu eliyor. TASIYICI
// DEGILDIR ve oyle gate'lenmez.
func blockIsPAA(n *html.Node) bool {
	found := false
	walkElems(n, func(e *html.Node) bool {
		if hasClassToken(e, "related-question-pair") {
			found = true
			return false
		}
		return true
	})
	return found
}

// blockHasExternalHost — blokta de-redirect edilmis hedefi MUTLAK http(s) ve Google
// mulku OLMAYAN en az bir anchor var mi. Bu filtre yapisaldir: goreli /search? onerileri
// "mutlak http(s)" sartiyla zaten elenir.
func blockHasExternalHost(n *html.Node) bool {
	found := false
	walkElems(n, func(e *html.Node) bool {
		if e.Data != "a" {
			return true
		}
		raw := rawAnchorHref(e)
		if raw == "" {
			return true
		}
		dest := deredirect(raw)
		if !strings.HasPrefix(dest, "http://") && !strings.HasPrefix(dest, "https://") {
			return true
		}
		if isGoogleProperty(dest) {
			return true
		}
		found = true
		return false
	})
	return found
}

// collectRankBlocks — belge sirasinda EN-ICTEKI .MjjYud bloklarini toplar.
// "En-icteki" (icinde baska .MjjYud bulunmayan) SART: bugun ic ice gecme 0 oldugu icin
// bedava, ama Google ic ice bir varyant dondurdugunde "dis blogu say + inme" kurali
// sayfayi TEK bloga cokertir ("her zaman 1" sorunu). En-icteki kuralla cokme yerine
// BOLUNME olur — zararsiz.
func collectRankBlocks(root *html.Node) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && hasClassToken(n, rankBlockClass) && !containsRankBlock(n) {
			out = append(out, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func containsRankBlock(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && hasClassToken(c, rankBlockClass) {
			return true
		}
		if containsRankBlock(c) {
			return true
		}
	}
	return false
}

// blockHasOpaqueResult — YENI SERP BICIMINDE blok bir organik sonuc tasiyor mu.
//
// Yeni bicimde blokta MUTLAK dis host YOK (href /goto?url=<opak token>), bu yuzden
// blockHasExternalHost tum bloklari dusururdu (OrganicRank ok=false, sira istatistigi
// uretilmezdi). Bunun yerine kural: BLOKTA BASLIK (<h3>/role=heading) + opak sarmalayici anchor.
//
// ⚠ GORUNEN URL BU YUKLEMIN SARTI DEGIL, YALNIZ SUZGECIDIR: gorunen URL VARSA google
// olmamali; YOKSA blok yine sayilir.
func blockHasOpaqueResult(n *html.Node) bool {
	hasTitle := false
	walkElems(n, func(e *html.Node) bool {
		if r, _ := attrOf(e, "role"); e.Data == "h3" || r == "heading" {
			hasTitle = true
			return false
		}
		return true
	})
	if !hasTitle {
		return false
	}
	found := false
	walkElems(n, func(e *html.Node) bool {
		if e.Data != "a" || !IsOpaqueWrapper(rawAnchorHref(e)) {
			return true
		}
		if s := AnchorShownURL(e); s != "" && isGoogleProperty(s) {
			return true // gorunen URL VAR ve google -> bu anchor sonuc sayilmaz
		}
		found = true
		return false
	})
	return found
}

// blockHasSectionHeading — blokta BOLUM BASLIGI (isSectionHeading) var mi.
// Modul (Haberler/Top stories, Videolar, Yerler, Gorseller, AI Ozeti, varlik paneli...)
// kendi basligini bu seviyede tasir; organik sonucun basligi seviye 3'tur (<h3> ya da
// role="heading" aria-level="3") ve ilk organik bloktaki "Web sonuclari" etiketi
// role/aria-level TASIMAYAN duz <h2>'dir. Blogun TAMAMI taranir: AI Mode / yerel paket
// bloklarinda ilk baslik h1/h2'dir, seviye-2 basligi asagidadir.
func blockHasSectionHeading(n *html.Node) bool {
	found := false
	walkElems(n, func(e *html.Node) bool {
		if isSectionHeading(e) {
			found = true
			return false
		}
		return true
	})
	return found
}

// isSectionHeading — oge BOLUM BASLIGI mi: role="heading" aria-level="2" (seviye degeri
// bosluk toleransli). blockHasSectionHeading ve unitStartsWithSection AYNI tanimi kullanir.
func isSectionHeading(e *html.Node) bool {
	if r, _ := attrOf(e, "role"); r != "heading" {
		return false
	}
	lv, _ := attrOf(e, "aria-level")
	return strings.TrimSpace(lv) == "2"
}

// titleAnchorCount — blokta BASLIK BAGLANTISI (isTitleAnchor) sayisi.
func titleAnchorCount(n *html.Node) int {
	c := 0
	walkElems(n, func(e *html.Node) bool {
		if isTitleAnchor(e) {
			c++
		}
		return true
	})
	return c
}

// isTitleAnchor — oge BASLIK BAGLANTISI mi: href'li anchor ve ALT AGACINDA sonuc basligi
// (<h3> | role="heading"). Organik sonucun basligi kendi baglantisinin ICINDEDIR.
func isTitleAnchor(e *html.Node) bool {
	if e.Data != "a" || rawAnchorHref(e) == "" {
		return false
	}
	has := false
	walkElems(e, func(x *html.Node) bool {
		if r, _ := attrOf(x, "role"); x.Data == "h3" || r == "heading" {
			has = true
			return false
		}
		return true
	})
	return has
}

// blockHasResultURL — blokta sonuc adresi (resultDomainKey) tasiyan en az bir anchor var mi.
func blockHasResultURL(n *html.Node) bool {
	found := false
	walkElems(n, func(e *html.Node) bool {
		if e.Data == "a" && resultDomainKey(e) != "" {
			found = true
			return false
		}
		return true
	})
	return found
}

// blockIsModule — blok bir SERP MODULU mu (organik sonuc DEGIL). Uc yapisal isaret, METNE
// bakmaz (SERP dili cerezin hl'sine gore degisiyor):
//  1. BOLUM BASLIGI (blockHasSectionHeading): Haberler, Videolar, Yerler, Gorseller, AI
//     Ozeti, varlik paneli...
//  2. BASLIK BAGLANTISI YOK: hicbir anchor baslik tasimiyor — kucuk-resim seridi ya da
//     panel (Kisa videolar, Gorseller, varlik paneli "Hakkinda").
//  3. BASLIKLI KART SERIDI: >=2 baslik baglantisi VE hicbir sonuc adresi yok (Tarifler).
//     Sitelink'li organik blokta ana sonucun adresi vardir; bu isarete takilmaz.
func blockIsModule(n *html.Node) bool {
	if blockHasSectionHeading(n) {
		return true
	}
	return titleMarksModule(n)
}

// titleMarksModule — modulun BASLIK BAGLANTISI isaretleri (blockIsModule 2 ve 3; varlik paneli
// birimi de AYNI isaretleri kullanir): hic baslik baglantisi yok ya da >=2 baslik baglantisi ve
// hic sonuc adresi yok.
func titleMarksModule(n *html.Node) bool {
	t := titleAnchorCount(n)
	return t == 0 || (t >= 2 && !blockHasResultURL(n))
}

// kpOverviewID — varlik paneli butun-sayfa duzeninde "Genel bakis" sekmesinin id'si.
const kpOverviewID = "kp-wp-tab-overview"

// kpOverview — kpOverviewID'yi tasiyan ve ELEMENT cocugu olan ILK oge; yoksa nil. Ayni id'li
// COCUKSUZ bir oge daha olabilir (sekmenin disinda) — secilmez.
func kpOverview(root *html.Node) *html.Node {
	var out *html.Node
	walkElems(root, func(e *html.Node) bool {
		if id, _ := attrOf(e, "id"); id != kpOverviewID {
			return true
		}
		for c := e.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				out = e
				return false
			}
		}
		return true
	})
	return out
}

// collectRankUnits — SIRA BIRIMLERI (belge sirasinda) + varlik paneli genel bakis sekmesi
// (yoksa nil). Sekme yoksa birimler collectRankBlocks'un en-icteki .MjjYud bloklaridir — sayim
// AYNEN korunur. Sekme varsa orada TEK bir .MjjYud butun paneli ve organik sonuclari sarar;
// o dev blok tek basina sayilsa panel sayfasinda sira hic uretilmezdi. Orada birim, sekmenin
// DOGRUDAN ELEMENT COCUGUDUR: her organik sonuc ve her modul ayri bir cocuktur; sonuc tasimayan
// cocuklar (bos kapsayicilar vb.) countedBlocks'un aday sartiyla elenir. Sekmeyi SARAN .MjjYud
// birim olmaz (icine inilir); sekmenin icine inilmez; sekme disindaki en-icteki .MjjYud'lar
// normal birim olarak kalir. Yalniz ILK dolu sekme kullanilir.
func collectRankUnits(root *html.Node) ([]*html.Node, *html.Node) {
	ov := kpOverview(root)
	if ov == nil {
		return collectRankBlocks(root), nil
	}
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n == ov {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode {
					out = append(out, c)
				}
			}
			return
		}
		if kpOutsideUnit(n, ov) {
			out = append(out, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out, ov
}

// kpOutsideUnit — panel sayfasinda sekme DISINDAKI bir sira birimi mi: en-icteki .MjjYud ve sekmeyi
// ICERMIYOR (sekmeyi saran .MjjYud birim olmaz, icine inilir). collectRankUnits ve kpWrapperStray
// AYNI tanimi kullanir.
func kpOutsideUnit(n, ov *html.Node) bool {
	return n.Type == html.ElementNode && hasClassToken(n, rankBlockClass) && !containsRankBlock(n) && !isDescendant(n, ov)
}

// kpWrapperStray — sekmeyi SARAN .MjjYud'larin EN DISTAKININ (sargi) icinde; sekmenin ve sekme
// disindaki sira birimlerinin (en-icteki .MjjYud) DISINDA sonuc benzeri baslik baglantisi var mi:
// isTitleAnchor ve dis sonuc adresi (resultDomainKey) ya da opak sarmalayici (/goto?). Birim kurali
// sargida bu ikisinin disinda kalan icerigi SAYMAZ; orada bir organik sonuc sekmeden once
// geliyorsa arkasindaki her sira bir kuculurdu (sahte dusuk). Boyle bir sayfada sayim GUVENILMEZ
// sayilir (rankBlocks ok=false): yanlis sayi yerine "–". Sekme disindaki sira birimleri
// (sarginin icinde olsalar bile) normal kuralla sayilir/elenir, denetime girmez. Ic (/search)
// baglantilar ve basliksiz baglantilar sonuc degildir.
func kpWrapperStray(ov *html.Node) bool {
	var w *html.Node
	for p := ov.Parent; p != nil; p = p.Parent {
		if hasClassToken(p, rankBlockClass) {
			w = p
		}
	}
	if w == nil {
		return false
	}
	var stray func(*html.Node) bool
	stray = func(n *html.Node) bool {
		if n == ov {
			return false
		}
		if n.Type == html.ElementNode {
			if kpOutsideUnit(n, ov) {
				return false
			}
			if isTitleAnchor(n) && (resultDomainKey(n) != "" || IsOpaqueWrapper(rawAnchorHref(n))) {
				return true
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if stray(c) {
				return true
			}
		}
		return false
	}
	return stray(w)
}

// unitStartsWithSection — birimde belge sirasinda ILK baslik olayi bolum basligi mi (true), yoksa
// baslik baglantisi mi (false); ikisi de yoksa false. Ayni oge ikisi birden ise (role="heading"
// aria-level="2" tasiyan bir baglanti — or. baglantili modul basligi) bolum basligi sayilir: daha
// olasi sinif — Google'da seviye-2 baslik modul basligidir, organik sonucun basligi seviye 3'tur.
func unitStartsWithSection(u *html.Node) bool {
	sect := false
	walkElems(u, func(e *html.Node) bool {
		if isSectionHeading(e) {
			sect = true
			return false
		}
		if isTitleAnchor(e) {
			return false
		}
		return true
	})
	return sect
}

// kpUnitIsModule — varlik paneli BIRIMI modul mu. blockIsModule'den TEK farki bolum basligi
// isaretidir: birim ancak bolum basligi ILK baslik baglantisindan ONCE geliyorsa moduldur.
// Panelde resmi sitenin sonucu kendi "Latest from <site>" seridiyle AYNI birimde gelebiliyor:
// sonuc basligi once, serit basligi sonra. Bu birim TEK organik sonuctur; blockIsModule onu
// duserdi ve arkasindaki her sira bir kuculurdu (sahte dusuk — bestRank icin tehlikeli yon).
// Panel modulleri (Haberler, Videolar, "What people are saying"...) bolum basligiyla BASLAR;
// basliksiz "Profiles" seridi gibi istisnalarda baslik baglantisi yoktur.
func kpUnitIsModule(u *html.Node) bool {
	if unitStartsWithSection(u) {
		return true
	}
	return titleMarksModule(u)
}

// unitIsModule — birim modul mu: varlik paneli birimi (sekmenin DOGRUDAN cocugu)
// kpUnitIsModule ile, diger her blok blockIsModule ile. Normal sayfada kural DEGISMEZ: orada
// baslik baglantisindan SONRA gelen bolum basligi da modul isaretidir.
func unitIsModule(b, ov *html.Node) bool {
	if ov != nil && b.Parent == ov {
		return kpUnitIsModule(b)
	}
	return blockIsModule(b)
}

// countedBlocks — sayilan (organik) birimler, belge sirasinda. Birimler collectRankUnits'ten,
// modul karari unitIsModule'den gelir.
func countedBlocks(root *html.Node) []*html.Node {
	var out []*html.Node
	units, ov := collectRankUnits(root)
	for _, b := range units {
		// OR-UZANTISI: mevcut kural (blockHasExternalHost) KORUNUR, yenisi (blockHasOpaqueResult)
		// eklenir. Yerine gecme YAZILAMAZ: eski bicim sonuclarini dusururdu.
		if !(blockHasExternalHost(b) || blockHasOpaqueResult(b)) || blockIsAd(b) || blockIsPAA(b) || unitIsModule(b, ov) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// resultDomainKey — anchor'in SONUC alan adi anahtari: kayitli alan (eTLD+1, www'suz;
// sameRegDomain ile ayni normalizasyon), sonuc degilse "". Yeni bicimde (/goto?) kaynak
// anchor'daki gorunen URL'dir, eski bicimde de-redirect edilmis href. Google mulku sayilmaz.
func resultDomainKey(a *html.Node) string {
	raw := rawAnchorHref(a)
	if raw == "" {
		return ""
	}
	u := deredirect(raw)
	if IsOpaqueWrapper(raw) {
		u = AnchorShownURL(a)
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return ""
	}
	if isGoogleProperty(u) {
		return ""
	}
	h := strings.TrimPrefix(strings.ToLower(hostOf(u)), "www.")
	if h == "" {
		return ""
	}
	if reg, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil {
		return reg
	}
	return h
}

// blockIsCollapsed — blok BIRDEN COK organik sonucu yutmus mu: >=2 FARKLI sonuc alan adi.
// Sitelink'ler ayni alan adindadir (yeni bicimde gorunen URL'leri de yoktur), tetiklemez.
// Varlik paneli SERP'inde (#kp-wp-tab-overview) TEK bir .MjjYud butun paneli + organik
// sonuclari sarabilir; bugun orada birim sekmenin cocugudur (collectRankUnits). Bu, birim
// sinirini KACIRAN bir cokmeye (or. sekme yapisi degisirse) karsi ikinci savunmadir.
func blockIsCollapsed(n *html.Node) bool {
	first, collapsed := "", false
	walkElems(n, func(e *html.Node) bool {
		if e.Data != "a" {
			return true
		}
		k := resultDomainKey(e)
		switch {
		case k == "":
		case first == "":
			first = k
		case k != first:
			collapsed = true
			return false
		}
		return true
	})
	return collapsed
}

// rankBlocks — sayilan bloklar + sayimin guvenilirligi. ok=false: hic blok yok (secici
// kaymasi), blok > rankMaxBlocks (filtre gerilemesi), cokmus blok var ya da varlik paneli
// sargisinda, sekmenin ve sira birimlerinin disinda sonuc benzeri baslik baglantisi var
// (kpWrapperStray).
func rankBlocks(root *html.Node) (blocks []*html.Node, ok bool) {
	blocks = countedBlocks(root)
	if len(blocks) == 0 || len(blocks) > rankMaxBlocks {
		return blocks, false
	}
	for _, b := range blocks {
		if blockIsCollapsed(b) {
			return blocks, false
		}
	}
	if ov := kpOverview(root); ov != nil && kpWrapperStray(ov) {
		return blocks, false
	}
	return blocks, true
}

// organicBlockCount — belgedeki sayilan blok adedi + guven. Testler icin (paket-ici).
func organicBlockCount(root *html.Node) (n int, ok bool) {
	b, ok := rankBlocks(root)
	return len(b), ok
}

// OrganicTarget — match'in kabul ettigi bir anchor TASIYAN ILK sayilan organik birim: hedefin
// TIKLANACAGI birim ve 1-tabanli SAYFA-ICI SIRASI. Cagiran KENDI hedef-eslesme kuralini verir
// (browser: anchorMatchesHost; request: anchorDest + domainMatch). Hedef once bir modulde /
// yerel pakette / reklamda gorunse de tiklama ve sira ORGANIK sonucundan gelir.
//
//	ok=true,  unit != nil  hedefin organik birimi; rank onun sirasi (istatistige girer).
//	ok=true,  unit == nil  sayfada organik sonuc var ama hedefinki yok: hedef YALNIZ reklamda /
//	                       yerel pakette / modul kartinda -> TIKLANMAZ, "hedef yok".
//	ok=false               organik yapi GUVENILMEZ (hic blok yok = secici kaymasi, blok >
//	                       rankMaxBlocks = filtre gerilemesi, cokmus blok, varlik paneli
//	                       sargisinda sekme ve birimler disinda sonuc = kpWrapperStray): unit/rank
//	                       anlamsiz; cagiran bugunku secime duser, REKLAM HARIC (IsAdAnchor),
//	                       sira guvensiz.
//
// SANAL SIRA URETILMEZ: eski "onceki blok + 1" modul sayfanin basindaysa 1 veriyordu; bestRank
// EN KUCUGU aldigi icin tek ornek gostergeyi kilitlerdi. SABIT 1 de ASLA URETILMEZ — eski kod h3
// tasimayan eslesmede 1 donuyordu.
func OrganicTarget(root *html.Node, match func(a *html.Node) bool) (unit *html.Node, rank int, ok bool) {
	if root == nil || match == nil {
		return nil, 0, false
	}
	blocks, ok := rankBlocks(root)
	if !ok {
		return nil, 0, false
	}
	for i, b := range blocks {
		hit := false
		walkElems(b, func(e *html.Node) bool {
			if e.Data == "a" && match(e) {
				hit = true
				return false
			}
			return true
		})
		if hit {
			return b, i + 1, true
		}
	}
	return nil, 0, true
}

// IsAdAnchor — anchor bir REKLAM mi: kendisi ya da bir atasi data-text-ad tasiyor ya da reklam
// bolgesinde (id tads | tadsb | bottomads). blockIsAd'in anchor-yonlu esidir; blockIsAd yalniz blogun
// ICINE baktigi icin reklam bolgesinin icinde kalan bir blogu organik sayabilir. Iki kullanim:
// (1) iki modda hedefin organik eslesmesi isaretli baglantiyi saymaz (boyle bir blok hic tiklama
// birimi olmaz); (2) organik yapi guvenilmezken (OrganicTarget ok=false) bugunku secim reklami
// atlar. href'teki /aclk? burada ARANMAZ: o anchor hedef olarak hic eslesmez (request'te
// organicDest onu aday saymaz; bulucuda anchorMatchesHost /aclk? sarmalayicisini cozmez).
func IsAdAnchor(a *html.Node) bool {
	for p := a; p != nil; p = p.Parent {
		if p.Type != html.ElementNode {
			continue
		}
		if _, ok := attrOf(p, "data-text-ad"); ok {
			return true
		}
		if id, _ := attrOf(p, "id"); id == "tads" || id == "tadsb" || id == "bottomads" {
			return true
		}
	}
	return false
}

// OrganicRank — target dugumunu ICEREN sayilan organik blogun sirasi; target sayilan bir
// blokta degilse ya da sayim guvenilmezse ok=false. Uretim yolu OrganicTarget'tir.
func OrganicRank(root, target *html.Node) (rank int, ok bool) {
	if root == nil || target == nil {
		return 0, false
	}
	blocks, ok := rankBlocks(root)
	if !ok {
		return 0, false
	}
	for i, b := range blocks {
		if b == target || isDescendant(b, target) {
			return i + 1, true
		}
	}
	return 0, false
}

func isDescendant(root, n *html.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p == root {
			return true
		}
	}
	return false
}

// walkElems — alt-agactaki ELEMENT dugumlerini gezer; fn false donerse durur.
func walkElems(n *html.Node, fn func(*html.Node) bool) {
	var walk func(*html.Node) bool
	walk = func(x *html.Node) bool {
		if x.Type == html.ElementNode && !fn(x) {
			return false
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			if !walk(c) {
				return false
			}
		}
		return true
	}
	walk(n)
}

// hasClassToken — class niteliginde TAM jeton eslemesi (alt dize DEGIL).
func hasClassToken(n *html.Node, token string) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, a := range n.Attr {
		if a.Key != "class" {
			continue
		}
		for _, f := range strings.Fields(a.Val) {
			if f == token {
				return true
			}
		}
	}
	return false
}
