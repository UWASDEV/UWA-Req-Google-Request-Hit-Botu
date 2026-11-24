package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// targets.go — COKLU "Anahtar Kelime + Site" SETI.
//
// KURAL: setler arasinda KOSULSUZ RASTGELE, set icinde kelimeler arasinda yine KOSULSUZ
// RASTGELE. Duzlestirme (tum kelimeleri tek havuza atip cekmek) YANLIS OLURDU: 3 kelimeli
// bir set, 1 kelimelinin UC KATI trafik alirdi. Iki bagimsiz duzgun cekim.
//
// BIRIM "SET" DEGIL "HEDEF": her (kelime, site) cifti bagimsiz bir hedeftir; sete gore
// anahtarlamak, 3 kelimeli bir sette k1'in aramasini k2'ye karistirirdi. Analiz YOK: hedef
// yalnizca degismez kelime+domain+setIdx tasir.

const (
	maxSets     = 10 // ust sinir: set sayisi
	maxKeywords = 10 // ust sinir: set basina kelime sayisi
)

// KeywordSet — bir "Anahtar Kelime + Site" seti. Keywords AYRISTIRILMIS gelir (arayuz
// virgulle boler); motor HAM string kabul etmez.
type KeywordSet struct {
	Keywords []string `json:"keywords"`
	Domain   string   `json:"domain"`
}

// target — motorun IC birimi (degismez: kelime + domain + setIdx). targets KURULDUKTAN
// SONRA uzunlugu da sirasi da DEGISMEZ.
type target struct {
	keyword string
	domain  string
	setIdx  int
}

var (
	targets      []target
	targetActive []bool  // uygunsuz bulunanlar false; `active` DEGIL (cookieselect.go'da alan adi)
	drawSets     [][]int // YALNIZ aktif hedefler; bos kalan set LISTEDE YOK.
	// YAZMA-BIR-KEZ: worker'lar baslamadan once kurulur, sonra SALT-OKUNUR. pickTarget onu
	// 200 goroutine'den kilitsiz okuyor; calisma aninda yeniden kurmak slice-header yarisi olurdu.
)

// tgtRandIntn — hedef seciminin rastgeleligi. pickRandIntn'den AYRI: o, cerez seciminin dikisi
// (cookieselect.go) ve testlerde `func(int)int{return 0}`'a cekiliyor; paylasmak iki ilgisiz
// altsistemi tek senkronsuz global uzerinden baglardi.
var tgtRandIntn = rand.Intn

// normalizeSets — YERINDE MUTASYON YAPMAZ (sig cfg kopyasi Sets dizisini paylasir). IDEMPOTENT.
//
// SIRA BAGLAYICI: once temizle, SONRA Keyword/Domain'i sabitle. Tersi olsaydi temizlik Sets'i
// bosalttiginda pickTarget'in fallback'i artik var olmayan bir kelimeyi dondururdu.
// Kirpma SESSIZ OLMAZ: kesme olursa cagiran type:"info" basar (bkz. normalizeSetsInfo).
func normalizeSets(c Config) Config {
	out := make([]KeywordSet, 0, maxSets)
	for _, ks := range c.Sets {
		kws := make([]string, 0, len(ks.Keywords))
		for _, k := range ks.Keywords {
			if k = strings.TrimSpace(k); k != "" {
				kws = append(kws, k)
			}
		}
		if len(kws) > maxKeywords {
			kws = kws[:maxKeywords]
		}
		dom := strings.TrimSpace(ks.Domain)
		if len(kws) == 0 || dom == "" {
			continue
		}
		out = append(out, KeywordSet{Keywords: kws, Domain: dom})
		if len(out) == maxSets {
			break
		}
	}
	// GERIYE UYUMLULUK: eski tek-alanli JSON.
	if len(out) == 0 && strings.TrimSpace(c.Keyword) != "" && strings.TrimSpace(c.Domain) != "" {
		out = append(out, KeywordSet{
			Keywords: []string{strings.TrimSpace(c.Keyword)},
			Domain:   strings.TrimSpace(c.Domain),
		})
	}
	c.Sets = out
	// TERS YON: log satirlari ve eski yollar icin ilk hedefe sabitle. len>0 SARTI SART —
	// kosulsuz indekslemek temizlik sonrasi index-out-of-range olurdu.
	if len(out) > 0 {
		c.Keyword, c.Domain = out[0].Keywords[0], out[0].Domain
	}
	return c
}

// normalizeSetsTruncated — kirpma oldu mu (bildirim icin). normalizeSets SAF kalsin diye ayri.
func normalizeSetsTruncated(c Config) (sets, keywords bool) {
	n := 0
	for _, ks := range c.Sets {
		live := 0
		for _, k := range ks.Keywords {
			if strings.TrimSpace(k) != "" {
				live++
			}
		}
		if live == 0 || strings.TrimSpace(ks.Domain) == "" {
			continue
		}
		if live > maxKeywords {
			keywords = true
		}
		n++
	}
	return n > maxSets, keywords
}

// buildTargets — targets/targetActive/drawSets kurar ve durum dizilerini buyutur. IDEMPOTENT.
// TAMIR ARACI DEGIL: dusurmeden sonra yeniden cagrilirsa cfg.Sets'ten kurup dusurmeyi GERI ALIR.
func buildTargets(c Config) {
	targets = targets[:0]
	for si, ks := range c.Sets {
		for _, kw := range ks.Keywords {
			targets = append(targets, target{keyword: kw, domain: ks.Domain, setIdx: si})
		}
	}
	targetActive = make([]bool, len(targets))
	for i := range targetActive {
		targetActive[i] = true
	}
	rebuildDrawSets()
}

// setupTargets — normalizeSets (+ kirpma bildirimi) + buildTargets. ANALIZ YOK: tum hedefler
// aktif (buildTargets zaten targetActive=hepsi-true + rebuildDrawSets yapar).
func setupTargets() {
	dropSets, dropKw := normalizeSetsTruncated(cfg)
	cfg = normalizeSets(cfg)
	if dropSets {
		emit(LogMsg{Type: "info", Message: fmt.Sprintf(
			"En fazla %d anahtar kelime + site seti destekleniyor; fazlası dikkate alınmadı.", maxSets)})
	}
	if dropKw {
		emit(LogMsg{Type: "info", Message: fmt.Sprintf(
			"Bir set içinde en fazla %d anahtar kelime destekleniyor; fazlası dikkate alınmadı.", maxKeywords)})
	}
	buildTargets(cfg)
}

// rebuildDrawSets — YALNIZ aktif hedeflerden kurar; tum hedefleri dusen set LISTEYE ALINMAZ
// (aksi halde ic cekimde rand.Intn(0) PANIKLER ve worker'lar teker teker olur).
func rebuildDrawSets() {
	bySet := map[int][]int{}
	order := []int{}
	for i, t := range targets {
		if !targetActive[i] {
			continue
		}
		if _, ok := bySet[t.setIdx]; !ok {
			order = append(order, t.setIdx)
		}
		bySet[t.setIdx] = append(bySet[t.setIdx], i)
	}
	drawSets = drawSets[:0]
	for _, si := range order {
		drawSets = append(drawSets, bySet[si])
	}
}

// resetTargets — TEST hijyeni. targets/targetActive/drawSets'i temizler (durum dizilerine
// DOKUNMAZ). buildTargets cagiran her test t.Cleanup ile bunu kullanir; aksi halde paket
// global'leri sonraki testlere sizar (pickTarget bayat hedefi dondururdu).
func resetTargets() {
	targets, targetActive, drawSets = targets[:0], nil, drawSets[:0]
}

// pickTarget — KOSULSUZ RASTGELE set, sonra KOSULSUZ RASTGELE kelime. Tur basina TEK cagri,
// newSession()'dan ONCE (retry oturumu degistirir, HEDEFI DEGISTIRMEZ).
//
// FALLBACK: drawSets bos ise (cfg.Keyword/cfg.Domain dogrudan kurulmus, buildTargets
// kosmamis) tek-alan degerlerine duser. Guard olmasa `rand.Intn(0)` PANIKLERDI.
func pickTarget() (keyword, domain string, tgtIdx int) {
	if len(drawSets) == 0 {
		return cfg.Keyword, cfg.Domain, 0
	}
	s := drawSets[tgtRandIntn(len(drawSets))]
	if len(s) == 0 { // rebuildDrawSets yapi geregi engelliyor; savunmaci
		return cfg.Keyword, cfg.Domain, 0
	}
	i := s[tgtRandIntn(len(s))]
	return targets[i].keyword, targets[i].domain, i
}

// targetLabel — kullaniciya donuk log satirlari icin. Hedef yoksa eski tek-alan degerleri.
func targetLabel(tgtIdx int) (keyword, domain string) {
	if tgtIdx < 0 || tgtIdx >= len(targets) {
		return cfg.Keyword, cfg.Domain
	}
	return targets[tgtIdx].keyword, targets[tgtIdx].domain
}
