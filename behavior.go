package main

import "math"

// behavior.go — bir SERP oturumunun DAVRANISSAL profili. Kimlik (UA/CH/platform) Profile'dan;
// davranis (viewport, organik-sonuc geometrisi, mouse/scroll zarfi, dwell, CSI timing, tiklanan
// pozisyon) seed'den (tekrar-uretilebilir). me= log + client_204 viewport gerektirir.

type resultRect struct {
	position, x, y, width, height int
}

type csiTiming struct {
	wsrt, hst, sgl, sct, frts, frvt, prt, afts, aft int
	xjspls, xjsls, dcl, xjses, xjsee, xjs           int
	fcp, lcp, rqst, rspt, dit                       int
}

type behaviorProfile struct {
	mobile             bool
	biw, bih           int
	dpr                float64
	results            []resultRect
	bodyHeight         int
	mouseMoveCount     int
	mouseTravel        int
	scrollDepth        int
	serpDwellMs        int
	queryFormulationMs int
	clickedPosition    int
	csi                csiTiming
	imageCount         int
}

// screenSpec — CSS-px ekran + devicePixelRatio.
type screenSpec struct {
	cssW, cssH int
	dpr        float64
}

// Generic-model platform gercek-ekran tablolari (CSS=round(fiziksel/dpr)). Android GENERIC
// DEGIL (sec-ch-ua-model gercek cihazi adlandirir -> ekran DeviceModel'de); ama iOS/Win/macOS
// model="" (UA jenerik iPhone / Windows / Mac) -> gercek-cihaz ekranlarindan agirlikli
// orneklem (dpr GERCEK degerlerde: iOS 2/3, Win 1/1.25, Mac 2). Rastgele-bant DEGIL.
var iosScreens = []weightedItem[screenSpec]{
	{screenSpec{393, 852, 3}, 38}, // iPhone 15/16/14 Pro/15 Pro (1179x2556)
	{screenSpec{390, 844, 3}, 34}, // iPhone 13/14 (1170x2532)
	{screenSpec{402, 874, 3}, 20}, // iPhone 16 Pro (1206x2622)
	{screenSpec{375, 667, 2}, 8},  // iPhone SE 3 (750x1334)
}

var winScreens = []weightedItem[screenSpec]{
	{screenSpec{1920, 1080, 1}, 38},   // 1080p @100% (baskin)
	{screenSpec{1536, 864, 1.25}, 26}, // 1080p @125% laptop
	{screenSpec{1366, 768, 1}, 12},    // budget laptop
	{screenSpec{2560, 1440, 1}, 8},    // 1440p @100%
	{screenSpec{1600, 900, 1}, 6},
	{screenSpec{1440, 900, 1}, 6},
	{screenSpec{1280, 720, 1}, 4},
}

var macScreens = []weightedItem[screenSpec]{
	{screenSpec{1512, 982, 2}, 30},  // MacBook Pro 14 (3024x1964)
	{screenSpec{1280, 832, 2}, 24},  // MacBook Air 13 M3 (2560x1664)
	{screenSpec{1280, 800, 2}, 18},  // MacBook Pro 13 M2 (2560x1600)
	{screenSpec{1728, 1117, 2}, 14}, // MacBook Pro 16 (3456x2234)
	{screenSpec{1536, 960, 2}, 8},   // MacBook Pro 16 Intel (3072x1920)
	{screenSpec{1280, 720, 2}, 6},   // Mac mini 1440p (2560x1440)
}

// androidScreens — uaList'ten gelen BILINMEYEN Android model kodu icin gercekci fallback
// (bilinen 14 modelin ekran dagilimini yansitir). Bilinen kod screenForAndroidModel ile
// EXACT eslesir; bu tablo yalniz ozel/tanimsiz kodlar icin. ASLA masaustu 1280 dondurmez.
var androidScreens = []weightedItem[screenSpec]{
	{screenSpec{360, 780, 3}, 30},     // 1080x2340 (S24/S23/A35/A55/A54) - en yaygin
	{screenSpec{411, 914, 2.625}, 14}, // Pixel 1080x2400
	{screenSpec{384, 832, 3.75}, 12},  // Galaxy S-Ultra 1440x3120
	{screenSpec{407, 904, 3}, 12},     // 1220x2712 (Redmi/Xiaomi mid)
	{screenSpec{360, 800, 3}, 12},     // 1080x2400 yaygin
	{screenSpec{400, 890, 3}, 8},      // Xiaomi 14 1200x2670
	{screenSpec{480, 1056, 3}, 4},     // OnePlus 12 1440x3168
}

// screenForAndroidModel — bilinen model kodunun GERCEK ekrani (androidModels SSOT'undan).
// ok=false -> uaList'te ozel/bilinmeyen kod (cagiran androidScreens fallback'ine duser).
func screenForAndroidModel(code string) (screenSpec, bool) {
	for _, m := range androidModels {
		if m.Model == code {
			return screenSpec{m.ScreenW, m.ScreenH, m.DPR}, true
		}
	}
	return screenSpec{}, false
}

// viewportFor — cihaz GERCEK ekranindan (CH-model tutarli) viewport (biw/bih/dpr) + seed.
// Android: DeviceModel'in gercek ekrani (sec-ch-ua-model ile eslesir). iOS/Win/macOS:
// generic (model="") -> platform gercek-ekran tablosu. biw/bih = ic-viewport (ekrandan
// tarayici-chrome cikarilir); dpr = cihazin GERCEK degeri (rastgele bant DEGIL).
func viewportFor(prof Profile, r *simRng) (int, int, float64) {
	var sc screenSpec
	switch {
	case prof.Model.DPR > 0:
		// Android market-weight: sec-ch-ua-model'in gercek ekrani (CH<->viewport tutarli).
		sc = screenSpec{prof.Model.ScreenW, prof.Model.ScreenH, prof.Model.DPR}
	case prof.Platform == PlatformAndroid:
		// uaList Android (model DPR'siz): bilinen kod -> exact; degilse gercekci fallback.
		// ASLA masaustu 1280 verme (telefon sec-ch-ua-mobile:?1 + model ilan ediyor).
		if s, ok := screenForAndroidModel(prof.Model.Model); ok {
			sc = s
		} else {
			sc = weightedPick(r, androidScreens)
		}
	case prof.Platform == PlatformIOS:
		sc = weightedPick(r, iosScreens)
	case prof.Platform == PlatformWindows:
		sc = weightedPick(r, winScreens)
	case prof.Platform == PlatformMac:
		sc = weightedPick(r, macScreens)
	default:
		sc = screenSpec{1280, 800, 1}
	}
	return viewportFromScreen(sc, prof.Mobile, r)
}

// viewportFromScreen — CSS ekran + form-faktörden ic-viewport (innerWidth/Height). Mobil:
// biw=ekran genisligi (portre tam-genislik), bih=ekran-yuksekligi − URL/sistem cubugu
// (scroll'la degisir). Masaustu: pencere (cogu maximize) − scrollbar − ust chrome
// (sekme+omnibox+yer imi) − taskbar. dpr cihaz degeri (degismez).
func viewportFromScreen(sc screenSpec, mobile bool, r *simRng) (int, int, float64) {
	var biw, bih int
	if mobile {
		biw = sc.cssW
		bih = sc.cssH - r.intn(56, 132)
	} else {
		biw = sc.cssW - r.intn(0, 17)
		bih = sc.cssH - r.intn(112, 176)
	}
	if bih < 200 {
		bih = 200
	}
	if biw < 200 {
		biw = 200
	}
	return biw, bih, sc.dpr
}

// buildResultGeometry — organik sonuc rect'leri. Masaustu: search box altinda ortali
// tek sutun; mobil: neredeyse tam-genislik yigin kartlar. me= R rect'leri + click hedefi.
func buildResultGeometry(vw int, isMobile bool, r *simRng) []resultRect {
	count := r.intn(8, 10)
	var leftMargin, columnWidth, cursorY int
	if isMobile {
		leftMargin = r.intn(8, 18)
		columnWidth = vw - leftMargin*2
		cursorY = r.intn(120, 170)
	} else {
		leftMargin = r.intn(170, 240)
		cw := vw - leftMargin - r.intn(40, 120)
		if cw > 652 {
			cw = 652
		}
		columnWidth = cw
		cursorY = r.intn(150, 200)
	}
	res := make([]resultRect, 0, count)
	for i := 0; i < count; i++ {
		var h int
		if isMobile {
			h = r.intn(120, 190)
		} else {
			h = r.intn(95, 145)
		}
		res = append(res, resultRect{position: i + 1, x: leftMargin, y: cursorY, width: columnWidth, height: h})
		cursorY += h + r.intn(18, 40)
	}
	return res
}

// buildCsiTiming — CSI resource-timing degerleri. Mobil biraz daha yavas (radyo + zayif CPU).
func buildCsiTiming(r *simRng, isMobile bool) csiTiming {
	scale := 1.0
	if isMobile {
		scale = r.float(1.15, 1.6)
	}
	rr := func(lo, hi int) int { return int(math.Round(float64(r.intn(lo, hi)) * scale)) }

	hst := rr(12, 40)
	wsrt := rr(90, 220)
	sgl := wsrt + rr(60, 180)
	sct := sgl + rr(15, 60)
	frts := sct + rr(2, 12)
	frvt := frts + r.intn(0, 6)
	fcp := rr(35, 120)
	aft := frts + rr(10, 60)
	afts := aft
	prt := aft + rr(10, 60)
	lcp := aft + rr(20, 200)
	xjspls := lcp + rr(100, 320)
	xjsls := xjspls + r.intn(0, 8)
	dcl := xjsls + r.intn(1, 15)
	xjses := dcl + rr(200, 400)
	xjsee := xjses + r.intn(10, 40)
	xjs := xjsee
	rqst := sgl + rr(200, 420)
	rspt := rqst - rr(80, 200)
	if rspt < 0 {
		rspt = 0
	}
	dit := xjsee + rr(20, 120)
	return csiTiming{
		wsrt: wsrt, hst: hst, sgl: sgl, sct: sct, frts: frts, frvt: frvt, prt: prt, afts: afts, aft: aft,
		xjspls: xjspls, xjsls: xjsls, dcl: dcl, xjses: xjses, xjsee: xjsee, xjs: xjs,
		fcp: fcp, lcp: lcp, rqst: rqst, rspt: rspt, dit: dit,
	}
}

// buildBehavior — Profile + seed'den tam davranissal profil.
func buildBehavior(prof Profile, r *simRng) behaviorProfile {
	isMobile := prof.Mobile
	biw, bih, dpr := viewportFor(prof, r)
	results := buildResultGeometry(biw, isMobile, r)
	last := results[len(results)-1]
	bodyHeight := last.y + last.height + r.intn(400, 1400)

	var mouseMoveCount, mouseTravel int
	if isMobile {
		mouseMoveCount = r.intn(8, 60)
		mouseTravel = r.intn(120, 900)
	} else {
		mouseMoveCount = r.intn(40, 260)
		mouseTravel = r.intn(380, 2600)
	}
	scrollMax := bodyHeight - bih
	if scrollMax < 0 {
		scrollMax = 0
	}
	scrollDepth := r.intn(0, scrollMax)

	// HIZLI-GLANCE dwell. dwell beacon zamanlamasini BAGLAMAZ (beaconplan max()'te chain-terimi
	// kazanir; click ~load-burst zinciri kadar). serpDwellMs alani KORUNUR.
	dwellMode, dwellHi := 300.0, 1400.0
	formHi := 3800.0
	if isMobile {
		dwellMode, dwellHi = 400.0, 1600.0
		formHi = 5200.0
	}
	serpDwellMs := int(math.Round(r.gaussian(dwellMode, dwellHi)))
	// queryFormulationMs: olu-alan (yazilir, okunmaz) — gaussian draw'i RNG akis-hizalamasi
	// icin KORUNUR (cikarilirsa downstream seed sapar).
	queryFormulationMs := int(math.Round(r.gaussian(700, formHi)))

	// clickedPosition: ust siralar agirlikli (40/pos).
	posItems := make([]weightedItem[int], len(results))
	for i, rr := range results {
		w := 40 / rr.position
		if w < 1 {
			w = 1
		}
		posItems[i] = weightedItem[int]{value: rr.position, weight: w}
	}
	clickedPosition := weightedPick(r, posItems)

	return behaviorProfile{
		mobile: isMobile,
		biw:    biw, bih: bih, dpr: dpr,
		results: results, bodyHeight: bodyHeight,
		mouseMoveCount: mouseMoveCount, mouseTravel: mouseTravel, scrollDepth: scrollDepth,
		serpDwellMs: serpDwellMs, queryFormulationMs: queryFormulationMs,
		clickedPosition: clickedPosition,
		csi:             buildCsiTiming(r, isMobile),
		imageCount:      r.intn(3, 22),
	}
}
