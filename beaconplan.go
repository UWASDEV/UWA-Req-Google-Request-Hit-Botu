package main

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// beaconplan.go — gercek Chrome SERP oturumunun SIRALI, ZAMANLANMIS beacon dizisi. NAV
// (SERP GET) worker'da zaten yapildi; burada yalniz behavioral beacon'lar + ping:click
// uretilir. folsrch/sirt-mfl YOK (server-minted token gerekli -> 404; kapsam disi). Her
// adim MUTLAK offsetMs tasir (emitter hedef-offset'e-kadar-uyu ile re-sync eder).

type beaconKind int

const (
	beaconGET  beaconKind = iota // gen_204 / client_204 / async (GET, fire-and-forget)
	beaconPing                   // hyperlink-audit POST /url? (ved; ping=HIT-basari kriteri)
	beaconPost                   // gen_204 POST (sendBeacon-parity; ct=psnt click-nav; fire-and-forget)
)

type beaconStep struct {
	label    string
	kind     beaconKind
	url      string
	offsetMs int // nav/seqStart'tan MUTLAK ms; emitter hedef-offset'e-kadar uyur (re-sync)
}

const (
	gen204    = "https://www.google.com/gen_204"
	client204 = "https://www.google.com/client_204"
	asyncEP   = "https://www.google.com/async"
)

// qsOrdered — insertion-order query string (url.QueryEscape). Google param'lari
// decode ettiginden me=/rt= gibi ozel-karakterli degerler guvenle encode edilir.
func qsOrdered(pairs [][2]string) string {
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(p[0]))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(p[1]))
	}
	return b.String()
}

type beaconEntry struct {
	label  string
	kind   beaconKind
	url    string
	offset int
}

// buildBeaconPlan — davranissal profil + token'lar + tiklama ping'inden sirali plan.
// isChrome: async sourceid=chrome (Safari'de yok). pingURL: anchor'in ping attribute'u
// (mutlak /url?...ved); "" ise ping adimi eklenmez.
//
// suppress: bastirilacak adim ETIKETLERI (browser modu; request modu nil gecer). Kontrol
// add()'in GOVDESINDE -> URL kuruculari ve offset cekimleri argumanda oldugu icin her rng
// cekimi yine kosar, offset zinciri bozulmaz.
//
// realElapsedMs: SERP cekiminden bu ana kadar GERCEKTEN gecen sure; me= damgalarini emisyon
// anina hizalar. Request modu 0 gecer -> bugunku davranis.
//
// rebaseMs (donus): yeniden tabanlamanin cikardigi miktar; emitter onu uygular. 0 =
// tabanlama yok.
func buildBeaconPlan(bp behaviorProfile, tok sessionTokens, r *simRng, isChrome bool, pingURL string,
	suppress map[string]bool, realElapsedMs int64) (steps []beaconStep, rebaseMs int) {
	ei := tok.ei
	opi := googleOPI

	// Oturum-SABIT CSI olcumleri: gercek sayfa-yuk bunlari BIR kez olcer -> aft ve TUM
	// t=all beacon'lari AYNI degeri tasir. all#1 vs all#2 farkli feid/dm/dtc ayni sayfada
	// FIZIKSEL imkansiz -> bot tell. Zamanla-BUYUYEN metrikler (imeh/cb/fld) per-beacon.
	dtc := r.intn(400, 900)
	stc := r.intn(90, 240)
	imac := r.intn(1, 6)
	aio := r.intn(3, 8)
	tsv := r.intn(250, 360)
	auxMem, auxNv, auxNet := buildAuxBlocks(r, bp.mobile) // feid (frame-id) + dm (RAM) sabit
	allRt := buildAllRt(bp.csi, r)                        // sayfa resource-timing (bir kez olculur)

	// csiScalars — ortak CSI blogu (imn'den itibaren; ei+rt cagirana ait). Wire sirasi:
	// ...atyp, ei, rt, imn, dtc, ... -> ei ve rt BLOKTAN ONCE eklenir. Oturum-sabit.
	csiScalars := func() [][2]string {
		return [][2]string{
			{"imn", strconv.Itoa(bp.imageCount)},
			{"dtc", strconv.Itoa(dtc)},
			{"stc", strconv.Itoa(stc)},
			{"ima", "0"}, {"imad", "0"}, {"imac", strconv.Itoa(imac)},
			{"aio", strconv.Itoa(aio)},
			{"wh", strconv.Itoa(bp.bih)},
			{"nt", "navigate"}, {"dt", ""},
			{"ts", strconv.Itoa(tsv)},
			{"nhp", "h3"}, {"ant", "replace"},
		}
	}

	buildAllURL := func() string {
		// Wire sirasi: atyp, ei, s, t, <csiScalars>, <extras: tbdba..p=bs.false>, rt (TAIL),
		// zx, opi. DIKKAT: t=aft'tan FARKLI — aft'ta rt ei'den HEMEN sonra; all'da rt en
		// SONDA (p=bs.false ile zx arasi).
		p := [][2]string{{"atyp", "csi"}, {"ei", ei}, {"s", "web"}, {"t", "all"}}
		p = append(p, csiScalars()...)
		p = append(p,
			[2]string{"tbdba", "0"}, [2]string{"tbdaa", "0"}, [2]string{"thdba", "0"}, [2]string{"thdaa", "0"},
			[2]string{"ime", "0"}, [2]string{"imeh", strconv.Itoa(r.intn(0, 2))}, [2]string{"imeha", "0"},
			[2]string{"imehb", "0"}, [2]string{"imea", "0"}, [2]string{"imeb", strconv.Itoa(r.intn(0, 4))},
			[2]string{"imel", "0"}, [2]string{"imed", "0"}, [2]string{"imeeb", "0"}, [2]string{"imexb", "0"},
			[2]string{"scp", "0"}, [2]string{"fld", strconv.Itoa(r.intn(900, 1800))},
			[2]string{"cb", strconv.Itoa(r.intn(90000, 130000))}, [2]string{"ucb", strconv.Itoa(r.intn(300000, 450000))},
			[2]string{"lts", strconv.Itoa(r.intn(90000, 130000))}, [2]string{"adh", ""},
			[2]string{"mem", auxMem}, [2]string{"nv", auxNv}, [2]string{"net", auxNet},
			[2]string{"hp", ""}, [2]string{"p", "bs.false"},
			[2]string{"rt", allRt}, [2]string{"zx", freshZx()}, [2]string{"opi", opi},
		)
		return gen204 + "?" + qsOrdered(p)
	}

	buildSlhURL := func(progress float64, elapsedMs int) string {
		p := [][2]string{
			{"atyp", "i"}, {"ei", ei}, {"ct", "slh"}, {"v", "t1"}, {"m", "V"}, {"aqid", tok.aqid},
			{"pv", strconv.FormatFloat(r.float(0.1, 0.95), 'f', 16, 64)},
			{"me", buildMeLog(bp, ei, tok.queryStartMs, r, progress, elapsedMs)},
			{"zx", freshZx()}, {"opi", opi},
		}
		return gen204 + "?" + qsOrdered(p)
	}

	// buildClickSlhURL — ct=slh TIKLAMA-navigasyon logu (dwell slh:me ile AYNI param yapisi;
	// me= = buildClickMeLog [click-trailer'li], dwell me= DEGIL). buildSlhURL refactor EDILMEZ:
	// ayni pv-once-me draw sirasi korunur, dwell bit-bit ayni. Sadece masaustunde cagirilir.
	buildClickSlhURL := func() string {
		p := [][2]string{
			{"atyp", "i"}, {"ei", ei}, {"ct", "slh"}, {"v", "t1"}, {"m", "V"}, {"aqid", tok.aqid},
			{"pv", strconv.FormatFloat(r.float(0.1, 0.95), 'f', 16, 64)},
			{"me", buildClickMeLog(bp, ei, tok.queryStartMs, r, realElapsedMs)},
			{"zx", freshZx()}, {"opi", opi},
		}
		return gen204 + "?" + qsOrdered(p)
	}

	var e []beaconEntry
	// KONTROL BURADA (cagri yerinin etrafinda DEGIL): URL kuruculari ve offset cekimleri
	// add(...)'in argumani; Go onlari add'e girmeden kosturur -> bastirma rng akisini
	// KAYDIRMAZ ve downstream offset zinciri bozulmaz.
	add := func(label string, kind beaconKind, u string, offset int) {
		if suppress[label] {
			return
		}
		e = append(e, beaconEntry{label, kind, u, offset})
	}

	// meElapsed — her adimin me= damgasi, o adimin GERCEK emisyon offset'ini anlatir:
	// realElapsedMs + (offset - rebaseMs). Boylece yeniden tabanlama ne yaparsa yapsin
	// zx - baseTs = (serpAt - queryStartMs) + jitter kalir; gelecek-tarihli me= YOK.
	meElapsed := func(offset int) int { return int(realElapsedMs) + (offset - rebaseMs) }

	asyncSourceID := ""
	if isChrome {
		asyncSourceID = "chrome"
	}

	// Load burst (page-load driven, sabit jitter'li offset). t=aft wire sirasi:
	// s, t, atyp, ei, rt, imn, dtc, ..., ant, opi (rt ei'den HEMEN sonra, opi SONDA).
	aftPairs := [][2]string{{"s", "web"}, {"t", "aft"}, {"atyp", "csi"}, {"ei", ei}, {"rt", buildAftRt(bp.csi)}}
	aftPairs = append(aftPairs, csiScalars()...)
	aftPairs = append(aftPairs, [2]string{"opi", opi})
	add("gen_204:aft", beaconGET, gen204+"?"+qsOrdered(aftPairs), r.intn(560, 760))

	chipOffset := r.intn(1040, 1240)
	add("gen_204:chipC", beaconGET, gen204+"?"+qsOrdered([][2]string{{"atyp", "i"}, {"ei", ei}, {"ct", "chipC:t"}, {"zx", freshZx()}, {"opi", opi}}), chipOffset)

	all1 := chipOffset + r.intn(3, 18)
	add("gen_204:all#1", beaconGET, buildAllURL(), all1)

	vp := all1 + r.intn(3, 18)
	add("client_204:viewport", beaconGET, client204+"?"+qsOrdered([][2]string{{"atyp", "i"}, {"biw", strconv.Itoa(bp.biw)}, {"bih", strconv.Itoa(bp.bih)}, {"dpr", strconv.FormatFloat(bp.dpr, 'f', -1, 64)}, {"ei", ei}, {"opi", opi}}), vp)

	slh1 := r.intn(1260, 1420)

	// rebaseMs — ILK buildSlhURL cagrisindan HEMEN ONCE. aft plan'in KURESEL minimumu
	// (560-760 < chipC 1040-1240 < digerlerinin hepsi), yani "ilk adim bastirildi mi" testi
	// tam olarak suppress["gen_204:aft"]. Kosulsuz yapilirsa request modunda ~660 cikar ve
	// her baseTs'i geriye kaydirirdi. Buradan SONRA eklenen hicbir adimin offset'i slh1'den
	// kucuk degildir (cs = slh1+[40,90] -> ... -> slhClick); DIKKAT: vp (1046-1276) slh1'i
	// (1260'tan) ASABILIR, o yuzden birlesime slh1 de girer.
	if suppress["gen_204:aft"] {
		rebaseMs = slh1
		for _, en := range e {
			if en.offset < rebaseMs {
				rebaseMs = en.offset
			}
		}
	}

	add("gen_204:slh:me#1", beaconGET, buildSlhURL(r.float(0.15, 0.3), meElapsed(slh1)), slh1)

	cs := slh1 + r.intn(40, 90)
	add("client_204:cs", beaconGET, client204+"?"+qsOrdered([][2]string{{"cs", "1"}, {"opi", opi}}), cs)

	bgasy := cs + r.intn(20, 70)
	bgasyPairs := [][2]string{{"ei", ei}, {"opi", opi}}
	if asyncSourceID != "" {
		bgasyPairs = append(bgasyPairs, [2]string{"sourceid", asyncSourceID})
	}
	bgasyPairs = append(bgasyPairs, [2]string{"yv", "3"}, [2]string{"cs", "0"}, [2]string{"async", "_fmt:jspb"})
	add("async:bgasy", beaconGET, asyncEP+"/bgasy?"+qsOrdered(bgasyPairs), bgasy)

	// Ongoing visibility (SIKISTIRILMIS: hizli-kullanici; kume bgasy'den hemen sonra, dwell
	// boyunca YAYILMAZ). Jitter'lar kucuk. dwell·fraction terimleri KORUNUR (yapi) ama chain
	// kazanir (dwell hizli-glance).
	dwell := bp.serpDwellMs
	all2 := maxInt(bgasy+r.intn(30, 120), int(float64(dwell)*r.float(0.30, 0.45)))
	add("gen_204:all#2", beaconGET, buildAllURL(), all2)

	slh2 := all2 + r.intn(2, 25)
	add("gen_204:slh:me#2", beaconGET, buildSlhURL(r.float(0.5, 0.7), meElapsed(slh2)), slh2)

	slh3 := maxInt(slh2+r.intn(40, 140), int(float64(dwell)*r.float(0.65, 0.85)))
	add("gen_204:slh:me#3", beaconGET, buildSlhURL(r.float(0.9, 1), meElapsed(slh3)), slh3)

	// RESULT CLICK — tiklama-ani ping sinyali (C). ct=psnt "B" beacon'i YOK: organik tikta
	// ct=psnt DEGIL ct=slh atilir. Gercek ct=slh tiklama-navigasyon logu (me= click-trailer'li)
	// asagida AYRI eklenir. psntOffset RNG draw'i da yok; buildBeaconPlan'in SONUNDA oldugu
	// icin downstream beacon draw'lari kaymaz.
	clickOffset := maxInt(slh3+r.intn(30, 110), int(float64(dwell)*r.float(0.9, 1)))

	// C (ping:click) — yalniz gercek ping URL varsa (ved tasir). Sentetik click YOK.
	if pingURL != "" {
		add("ping:click", beaconPing, pingURL, clickOffset)
	}

	// D (gen_204:slh:click) — ct=slh TIKLAMA-navigasyon logu (me= click-trailer'li). Gercek
	// Chrome her organik tikta ping'ten ~3ms SONRA atar. KOSULSUZ (ping'e bagli degil;
	// wrapper-only HIT'ler de alir) ama YALNIZ MASAUSTU (mobil me= grameri yok -> mobil
	// fabrike edilmez). beaconPost (sendBeacon-parity). Tum draw'lar buildBeaconPlan SONUNDA
	// -> RNG-terminal (downstream yok).
	if !bp.mobile {
		slhClickOffset := clickOffset + r.intn(2, 6)
		add("gen_204:slh:click", beaconPost, buildClickSlhURL(), slhClickOffset)
	}

	// --- 4 EK DAVRANISSAL gen_204 (TOKEN-SIZ -> bot-tell DEGIL) -----------------------------
	// EKLE: ct=srpf, t=fi (CSI), errsrp-init, pcon. HARIC: ct=psnt, ct=fa (seer server-ved),
	// vet/bl/lpl (bl server VE-tree) -> server-minted sahte = bot-tell.
	//
	// RNG-TERMINAL: TUM r.intn cekimleri buildBeaconPlan SONUNDA (mevcut son draw'dan SONRA;
	// mobilde o draw yok, yine terminal) -> mevcut draw-stream pozisyonlari bit-bit korunur ->
	// tum mevcut beacon offset'leri + me= DEGISMEZ.
	//
	// INVARYANT-1: her yeni offset < clickOffset (ping offset) -> sort sonrasi slh:click
	//   TERMINAL + ping len-2 KORUNUR.
	// INVARYANT-2: her yeni offset > chipC min -> steps[0]=chipC korunur. (errsrp/pcon =
	//   all1+[240..378] > chipC; srpf > slh2 > chipC; t=fi > slh3 > chipC.)
	// Hepsi masaustu+mobil; kind beaconGET (add() ile suppress-edilebilir; browser modu nil ->
	// hepsi cikar). Offset'ler mevcut degiskenlerden turer (yeni mid-seq draw yok).

	// ct=srpf — dwell-ici SERP-visibility ping'i (slh2 penceresi). YAPISAL: slh2+[10,60] < clickOffset
	// (clickOffset >= slh3+30 >= slh2+70 > slh2+60).
	srpfOff := slh2 + r.intn(10, 60)
	add("gen_204:srpf", beaconGET, gen204+"?"+qsOrdered([][2]string{
		{"atyp", "i"}, {"ei", ei}, {"ct", "srpf"}, {"zx", freshZx()}, {"opi", opi},
	}), srpfOff)

	// t=fi — ilk-girdi (first-input) CSI; pointerdown tiklamadan ONCE. clickOffset'ten geri
	// cekilir; slh3 altina inerse guard onu slh3 hemen ustune tasir (clickOffset >= slh3+30
	// oldugundan bumped deger de < clickOffset kalir). st = makul first-input gecikmesi (SABIT
	// DEGIL, tel-tell'i onler), fid = frame id.
	fiOff := clickOffset - r.intn(60, 120)
	if fiOff <= slh3 {
		fiOff = slh3 + r.intn(5, 20)
	}
	fiSt := r.intn(8000, 36000)
	fiFid := r.intn(8, 24)
	add("gen_204:t=fi", beaconGET, gen204+"?"+qsOrdered([][2]string{
		{"atyp", "csi"}, {"ei", ei}, {"s", "web"}, {"nt", "navigate"}, {"t", "fi"},
		{"et", "pointerdown"}, {"st", strconv.Itoa(fiSt)}, {"fid", strconv.Itoa(fiFid)},
		{"zx", freshZx()}, {"opi", opi},
	}), fiOff)

	// errsrp-init — SERP hata-raporlayici init. all1'den turer. CLAMP: all1-zinciri clickOffset-
	// zincirinden bagimsiz oldugundan nadiren errOff>=clickOffset olabilir; clamp onu click'in
	// HEMEN ALTINA ceker (INVARYANT-1 saglanir; clickOffset-30 > chipC oldugu icin INVARYANT-2
	// de korunur; clamp draw'i da terminal).
	errOff := all1 + r.intn(280, 360)
	if errOff >= clickOffset {
		errOff = clickOffset - r.intn(5, 30)
	}
	add("gen_204:errsrp", beaconGET, gen204+"?"+qsOrdered([][2]string{
		{"atyp", "i"}, {"ei", ei}, {"errsrp-init", "init"}, {"zx", freshZx()}, {"opi", opi},
	}), errOff)

	// pcon — passive-consent/privacy sinyali. all1'den turer; clamp errsrp ile ayni.
	pconOff := all1 + r.intn(240, 320)
	if pconOff >= clickOffset {
		pconOff = clickOffset - r.intn(5, 30)
	}
	add("gen_204:pcon", beaconGET, gen204+"?"+qsOrdered([][2]string{
		{"atyp", "i"}, {"ei", ei}, {"pcon", "0"}, {"dt19", "2"}, {"prm23", "0"}, {"zx", freshZx()}, {"opi", opi},
	}), pconOff)

	// Offset'e gore sirala; her adim MUTLAK offset'ini (nav/seqStart'tan ms) tasir. Emitter
	// (beacons.go) hedef-offset'e-kadar uyur (re-sync: RTT'yi absorbe eder, me= baseTs=
	// queryStartMs+offset ile wall-clock'u tutarli kilar). ILK adim ~660ms (aft) — SERP GET
	// doner donmez seqStart baslar.
	sort.SliceStable(e, func(i, j int) bool { return e[i].offset < e[j].offset })
	steps = make([]beaconStep, len(e))
	for i, en := range e {
		steps[i] = beaconStep{label: en.label, kind: en.kind, url: en.url, offsetMs: en.offset}
	}
	// GERI-OKUMA DEGISMEZI: rebaseMs != 0 iken sirala-sonrasi ilk adimin offset'ine esit.
	// Kendi hesabimizin (bastirma-farkindaligi) sort'un sonucuyla ayrismadigini garanti eder.
	return steps, rebaseMs
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
