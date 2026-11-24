package main

import (
	"fmt"
	"math"
	"strings"
)

// beaconfields.go — gen_204'un en zengin iki alani: rt= (CSI resource-timing) ve me=
// (client visibility + MOUSE/scroll log — "gercek kullanici SERP'e bakti ve mouse'u
// hareket ettirdi" sinyali). Byte-sadik.

const b64meAlpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// buildResultLogId — me= R-entry element-id ("CB<x>Q<yy>" sekli, 6-char).
func buildResultLogId(r *simRng) string {
	pick := func() byte { return b64meAlpha[r.intn(0, len(b64meAlpha)-1)] }
	return "CB" + string(pick()) + "Q" + string(pick()) + string(pick())
}

// buildBlockLogId — me= konteyner (results-container) element-id ("CA<x>Q<yy>" sekli).
// Konteyner token'lari CA-prefix (title/sonuc CB/CC/CD; konteyner CA).
func buildBlockLogId(r *simRng) string {
	pick := func() byte { return b64meAlpha[r.intn(0, len(b64meAlpha)-1)] }
	return "CA" + string(pick()) + "Q" + string(pick()) + string(pick())
}

// buildAftRt — kisa t=aft rt (above-the-fold alt kume).
func buildAftRt(c csiTiming) string {
	return fmt.Sprintf("wsrt.%d,hst.%d,sgl.%d,sct.%d,frts.%d,frvt.%d,prt.%d,afts.%d,aft.%d",
		c.wsrt, c.hst, c.sgl, c.sct, c.frts, c.frvt, c.prt, c.afts, c.aft)
}

// buildAllRt — uzun t=all rt (tam sayfa-yuk perf seti).
func buildAllRt(c csiTiming, r *simRng) string {
	dnst := r.intn(0, 4)
	rqstt := r.intn(2, 8)
	unt := r.intn(2, 8)
	return fmt.Sprintf(
		"hst.%d,sgl.%d,sct.%d,frts.%d,frvt.%d,prt.%d,afts.%d,aft.%d,xjspls.%d,xjsls.%d,dcl.%d,"+
			"xjses.%d,xjsee.%d,xjs.%d,fcp.%d,lcp.%d,wsrt.%d,cst.0,dnst.%d,rqst.%d,rspt.%d,rqstt.%d,"+
			"unt.%d,ppunt.0,cstt.%d,dit.%d",
		c.hst, c.sgl, c.sct, c.frts, c.frvt, c.prt, c.afts, c.aft, c.xjspls, c.xjsls, c.dcl,
		c.xjses, c.xjsee, c.xjs, c.fcp, c.lcp, c.wsrt, dnst, c.rqst, c.rspt, rqstt,
		unt, rqstt, c.dit)
}

// buildAuxBlocks — t=all icin mem/nv/net. isMobile: dm (cihaz RAM'i, GB) form-faktore
// gore — dm ham RAM'dir (navigator.deviceMemory DEGIL; 8-cap YOK). Mobilde telefon RAM
// katmanlari {6,8,12,16}, masaustunde {8,16,32}. sec-ch-ua-model 8GB'lik bir cihaz iken
// dm.32 tutarsizlik olur (bot tell).
func buildAuxBlocks(r *simRng, isMobile bool) (mem, nv, net string) {
	ujhs := r.intn(12, 40)
	tjhs := ujhs + r.intn(2, 12)
	jhsl := r.intn(3200, 5200)
	var dm int
	if isMobile {
		// Telefon RAM katmanlari 6-16GB (4GB'lik cihaz yok).
		dm = weightedPick(r, []weightedItem[int]{{6, 2}, {8, 4}, {12, 3}, {16, 2}})
	} else {
		dm = weightedPick(r, []weightedItem[int]{{8, 3}, {16, 4}, {32, 3}}) // masaustu
	}
	feid := buildUUID(r)
	ect := weightedPick(r, []weightedItem[string]{{"4g", 8}, {"3g", 1}})
	rtt := r.intn(50, 250)
	dl := weightedPick(r, []weightedItem[int]{{1500, 4}, {1900, 3}, {2350, 2}})
	mem = fmt.Sprintf("ujhs.%d,tjhs.%d,jhsl.%d,dm.%d", ujhs, tjhs, jhsl, dm)
	nv = "ne.1,feid." + feid
	net = fmt.Sprintf("dl.%d,ect.%s,rtt.%d,sd.0", dl, ect, rtt)
	return
}

func buildUUID(r *simRng) string {
	b := r.bytes(16)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := fmt.Sprintf("%x", b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// buildMeLog — me= visibility + mouse log. frameCount ard-arda visibility snapshot'i
// (group index 0,0,2). Frame'ler arasi scroll ilerler, mouse travel/move sayaci buyur:
// "bakti -> hareket etti -> scroll etti -> sonuca dogru hareket" ilerlemesi. progress
// (0..1) bu yayin arc'inin neresinde; elapsedMs snapshot timestamp'lerini ilerletir
// (gonderim ani ile tutarli -> me=↔zx clock gap yok).
func buildMeLog(bp behaviorProfile, ei string, queryStartMs int64, r *simRng, progress float64, elapsedMs int) string {
	if progress < 0.05 {
		progress = 0.05
	}
	if progress > 1 {
		progress = 1
	}
	if elapsedMs < 0 {
		elapsedMs = 0
	}
	baseTs := queryStartMs + int64(elapsedMs) - int64(r.intn(120, 600))

	// Daima-var chrome elemani (search box) kucuk-token formunda.
	chromeX := r.intn(70, 80)
	chromeY := r.intn(30, 40)
	chromeW := r.intn(88, 96)
	chromeH := r.intn(32, 36)

	// Bu emisyonun ramp ettigi kumulatif hedefler (progress ile olcekli).
	target := bp.results[bp.clickedPosition-1]
	desiredScrollAtFull := float64(target.y) - float64(bp.bih)*r.float(0.3, 0.6)
	if desiredScrollAtFull < 0 {
		desiredScrollAtFull = 0
	}
	targetScroll := int(math.Round(desiredScrollAtFull * progress))
	if targetScroll > bp.scrollDepth {
		targetScroll = bp.scrollDepth
	}
	targetMoves := int(math.Round(float64(bp.mouseMoveCount) * progress))
	targetTravel := int(math.Round(float64(bp.mouseTravel) * progress))

	frameCount := r.intn(2, 3)
	var seg []string
	seg = append(seg, fmt.Sprintf("%d:%d,V,0,0,%d,%d", r.intn(1, 3), baseTs, bp.biw, bp.bih))

	for frame := 0; frame < frameCount; frame++ {
		groupID := 0
		if frame == frameCount-1 {
			groupID = 2
		}
		f := float64(frame+1) / float64(frameCount)
		scrollY := int(math.Round(float64(targetScroll) * f))
		movesSoFar := int(math.Round(float64(targetMoves)*f)) + r.intn(-3, 5)
		if movesSoFar < 0 {
			movesSoFar = 0
		}
		travelSoFar := int(math.Round(float64(targetTravel)*f)) + r.intn(-20, 40)
		if travelSoFar < 0 {
			travelSoFar = 0
		}
		seg = append(seg, fmt.Sprintf("%d,B,%d", groupID, bp.bodyHeight))
		seg = append(seg, fmt.Sprintf("%d,N,1,%s", groupID, ei))
		seg = append(seg, fmt.Sprintf("%d,R,1,8,%d,%d,%d,%d", groupID, chromeX, chromeY-scrollY, chromeW, chromeH))
		for _, rr := range bp.results {
			seg = append(seg, fmt.Sprintf("%d,R,1,%s,%d,%d,%d,%d", groupID, buildResultLogId(r), rr.x, rr.y-scrollY, rr.width, rr.height))
		}
		seg = append(seg, fmt.Sprintf("%d,m,d:%d,x:%d,T", groupID, travelSoFar, movesSoFar))
	}
	seg = append(seg, "2,T")
	return strings.Join(seg, ":")
}

// buildClickMeLog — ct=slh tiklama-navigasyon logunun me= degeri. Grameri: DOCUMENT-frame
// snapshot @scroll≈0 (searchbox tok 7 + avatar tok 24 + tab-bar + konteyner-bTok + fold-ustu
// sonuc title'lari) + <ms>,x + VIEWPORT-frame click-trailer (h/G/c/G/e,C). fold-ustu tik ->
// 7-record (title snapshot'ta); fold-alti -> 8-record (inline title-R, DOCUMENT y). YALNIZ
// masaustu (buildBeaconPlan !bp.mobile ile cagirir; mobil me= grameri yok). rel = tik_viewport
// - eleman_viewport (scroll iptal olur). Snapshot koord document-y (asla negatif).
// elapsedMs — SERP cekiminden tika kadar gecen sure; YALNIZ pre-trailer dwell isaretcisine
// (%d,x) eklenir. Deltalarin TOPLAMI snapshot->tik suresidir; ikisine birden eklemek elapsed'i
// iki kez sayardi. %d,h bir hover->tik mikro-gecikmesi, okuma suresiyle olceklenmez. KIRPMA
// YOK: sabit bir (9000,x) her turda tekrar edip parmak izi olurdu.
func buildClickMeLog(bp behaviorProfile, ei string, queryStartMs int64, r *simRng, elapsedMs int64) string {
	clicked := bp.results[bp.clickedPosition-1]
	aboveFold := clicked.y+clicked.height <= bp.bih
	frac := r.float(0.3, 0.6) // her iki fold-dalinda da tuketilir (per-profil determinism netligi)
	scroll := 0
	if !aboveFold {
		scroll = clicked.y - int(float64(bp.bih)*frac)
		if scroll < 0 {
			scroll = 0
		}
	}
	tTok := buildResultLogId(r) // tiklanan title (CB); trailer + clicked/inline-R'de AYNI
	bTok := buildBlockLogId(r)  // konteyner (CA); trailer + konteyner-R'de AYNI
	ts := queryStartMs + int64(r.intn(300, 1500)) - int64(r.intn(120, 600))
	if ts < queryStartMs {
		ts = queryStartMs // sayfa-yuk snapshot'i sorgudan once olamaz
	}
	lm := bp.results[0].x // content sol-marj (chrome + sonuclar bu x'te hizali)

	var seg []string
	seg = append(seg, fmt.Sprintf("1:%d,V,0,0,%d,%d", ts, bp.biw, bp.bih))
	seg = append(seg, fmt.Sprintf("0,B,%d", bp.bodyHeight))
	seg = append(seg, fmt.Sprintf("0,N,1,%s", ei))
	// searchbox (tok 7, lm-hizali) + avatar (tok 24, sag-hizali biw-turevli)
	seg = append(seg, fmt.Sprintf("0,R,1,7,%d,36,92,34", lm))
	seg = append(seg, fmt.Sprintf("0,R,1,24,%d,32,40,40", bp.biw-r.intn(224, 232)))
	// tab-bar (yapisal blok; biw/lm-turevli, token'lar CB)
	seg = append(seg, fmt.Sprintf("0,R,1,%s,0,79,%d,54", buildResultLogId(r), bp.biw-r.intn(10, 20)))
	seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,85,861,48", buildResultLogId(r), lm))
	seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,85,723,48", buildResultLogId(r), lm+4))
	seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,85,76,48", buildResultLogId(r), lm-12))
	tabOff := [6]int{64, 124, 200, 281, 357, 434}
	tabW := [6]int{60, 60, 77, 81, 78, 89}
	for i := 0; i < 6; i++ {
		w := tabW[i] + r.intn(-3, 4)
		seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,85,%d,48", buildResultLogId(r), lm+tabOff[i], w))
		seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,85,%d,48", buildResultLogId(r), lm+tabOff[i], w))
	}
	// konteyner (bTok) — tum sonuclari kapsar (x=lm, y=ilk sonuc, h=son sonuc bottom - ilk sonuc y)
	last := bp.results[len(bp.results)-1]
	containerH := (last.y + last.height) - bp.results[0].y
	seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,%d,%d,%d", bTok, lm, bp.results[0].y, clicked.width, containerH))
	// sonuc title R'leri (BIRLESIK predikat -> straddle cift-emit YOK)
	for i, rr := range bp.results {
		if i == bp.clickedPosition-1 {
			if !aboveFold {
				continue // fold-alti tiklanan: yalniz inline title-R'de (trailer icinde)
			}
			seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,%d,%d,116", tTok, rr.x, rr.y, rr.width))
		} else {
			if rr.y >= bp.bih {
				continue // fold-alti tiklanmayan: snapshot'a girmez
			}
			seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,%d,%d,116", buildResultLogId(r), rr.x, rr.y, rr.width))
		}
	}
	// pre-trailer dwell marker (gercek elapsed'i SOGURAN tek delta)
	seg = append(seg, fmt.Sprintf("%d,x", int64(r.intn(1200, 9000))+elapsedMs))
	// --- click trailer (VIEWPORT-frame rel; scroll iptal) ---
	titleVpY := clicked.y - scroll
	W := clicked.width
	ax := clicked.x + r.intn(int(0.15*float64(W)), int(0.4*float64(W)))
	ay := titleVpY + 53
	relTX := ax - clicked.x
	relTY := ay - titleVpY // = 53
	relBX := ax - lm       // = relTX (clicked.x == lm)
	relBY := ay - (bp.results[0].y - scroll)
	seg = append(seg, fmt.Sprintf("%d,h,1,%s,i", r.intn(300, 3200), tTok))
	seg = append(seg, fmt.Sprintf("0,h,1,%s,i", bTok))
	seg = append(seg, fmt.Sprintf("%d,G,1,%s,%d,%d,1", r.intn(1, 5), tTok, relTX, relTY))
	seg = append(seg, fmt.Sprintf("0,c,%d,%d", ax, ay))
	if !aboveFold {
		// inline title-R (DOCUMENT y = clicked.y ham); tiklanan title BURADA tek yerde
		seg = append(seg, fmt.Sprintf("0,R,1,%s,%d,%d,%d,116", tTok, clicked.x, clicked.y, clicked.width))
	}
	seg = append(seg, fmt.Sprintf("0,G,1,%s,%d,%d", tTok, relTX, relTY))
	seg = append(seg, fmt.Sprintf("0,G,1,%s,%d,%d", bTok, relBX, relBY))
	seg = append(seg, fmt.Sprintf("%d,e,C", r.intn(1, 5)))
	return strings.Join(seg, ":")
}
