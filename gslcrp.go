package main

import (
	"encoding/base64"
	"strconv"
)

// gslcrp.go — Google omnibox gs_lcrp (ChromeSearchboxStats proto2) uretici (Chrome
// desktop/android variantlari). gs_lcrp = Base64Url proto2; omnibox autocomplete dropdown
// impression'larini tanimlar (imza/hash DEGIL, sorgu metni TASIMAZ). Gercek Chrome omnibox
// impression'i DAIMA tasir; gs_lcrp'siz impression non-omnibox isaretlenebilir (attribution).
// Yalniz Chrome (Android/Windows); Safari (iOS/macOS) gs_lcrp gondermez.

const (
	wireVarint = 0
	wireLen    = 2
)

func gsVarint(v uint64) []byte {
	var out []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		out = append(out, b)
		if v == 0 {
			break
		}
	}
	return out
}

func gsTag(field, wt int) []byte { return gsVarint(uint64(field<<3 | wt)) }

func gsVarintField(field int, v uint64) []byte {
	return append(gsTag(field, wireVarint), gsVarint(v)...)
}

func gsLenField(field int, payload []byte) []byte {
	out := gsTag(field, wireLen)
	out = append(out, gsVarint(uint64(len(payload)))...)
	return append(out, payload...)
}

// gsSuggestionBody — { index:1, type:2, subtypes:3* }.
func gsSuggestionBody(index, typ int, subtypes []int) []byte {
	body := append(gsVarintField(1, uint64(index)), gsVarintField(2, uint64(typ))...)
	for _, st := range subtypes {
		body = append(body, gsVarintField(3, uint64(st))...)
	}
	return body
}

type gsEntry struct {
	typ      int
	subtypes []int
	weight   int
}

type gsVariant struct {
	clientName      string
	pageClass       int
	zeroPrefix      bool
	numZeroPrefLo   int
	numZeroPrefHi   int
	primaryType     int
	primarySubtypes []int
	extras          []gsEntry
	extraLo         int
	extraHi         int
}

// Chrome variantlari (type/subtypes byte-exact). Yalniz uretilen Chrome platformlari
// (Android/Windows).
var gsChromeDesktop = gsVariant{
	clientName: "chrome", pageClass: 7, zeroPrefix: false, numZeroPrefLo: 0, numZeroPrefHi: 0,
	primaryType: 69, primarySubtypes: []int{57},
	extras: []gsEntry{{69, []int{60}, 8}, {69, []int{65}, 2}}, extraLo: 3, extraHi: 7,
}

var gsChromeAndroid = gsVariant{
	clientName: "chrome", pageClass: 7, zeroPrefix: true, numZeroPrefLo: 10, numZeroPrefHi: 18,
	primaryType: 69, primarySubtypes: []int{57},
	extras: []gsEntry{{69, []int{60}, 8}, {69, []int{65}, 2}}, extraLo: 3, extraHi: 7,
}

// buildGsLcrp — verilen Chrome variant + formulation-ms icin gs_lcrp Base64Url.
// Dropdown (yerel gecmis/bookmark — Google sunucu-dogrulayamaz) her cagride taze
// modellenir: primary + agirlikli rastgele extras; num_zero_prefix + formulation +
// randomize. Fabrikasyon degil (her entry gozlenen palette icinde).
func buildGsLcrp(v gsVariant, formulationMs int, r *simRng) string {
	// experiment_stats = "<formulationMs>j0j<pageClass>" (feature_triggered=0).
	expStats := strconv.Itoa(formulationMs) + "j0j" + strconv.Itoa(v.pageClass)

	// Dropdown: primary + randomize extras (agirlikli).
	type sug struct {
		typ      int
		subtypes []int
	}
	sugs := []sug{{v.primaryType, v.primarySubtypes}}
	if len(v.extras) > 0 {
		n := r.intn(v.extraLo, v.extraHi)
		items := make([]weightedItem[gsEntry], len(v.extras))
		for i, e := range v.extras {
			items[i] = weightedItem[gsEntry]{value: e, weight: e.weight}
		}
		for i := 0; i < n; i++ {
			e := weightedPick(r, items)
			sugs = append(sugs, sug{e.typ, e.subtypes})
		}
	}

	// proto2 serialize (field emisyon sirasi wire ile ayni).
	var out []byte
	out = append(out, gsLenField(2, []byte(v.clientName))...)
	for i, s := range sugs {
		out = append(out, gsLenField(6, gsSuggestionBody(i, s.typ, s.subtypes))...)
	}
	out = append(out, gsLenField(26, []byte(expStats))...)
	out = append(out, gsVarintField(37, uint64(r.intn(v.numZeroPrefLo, v.numZeroPrefHi)))...)
	zp := uint64(0)
	if v.zeroPrefix {
		zp = 1
	}
	out = append(out, gsVarintField(38, zp)...)

	return base64.RawURLEncoding.EncodeToString(out)
}

// gsLcrpForPlatform — platform -> gs_lcrp (Chrome yalniz; Safari "").
func gsLcrpForPlatform(pl Platform, formulationMs int, r *simRng) string {
	switch pl {
	case PlatformWindows:
		return buildGsLcrp(gsChromeDesktop, formulationMs, r)
	case PlatformAndroid:
		return buildGsLcrp(gsChromeAndroid, formulationMs, r)
	default:
		return "" // iOS/macOS Safari: gs_lcrp yok
	}
}
