package main

import (
	"math/rand"
	"strings"
	"unicode"
)

// caserand.go — arama terimi icin Turkce-duyarli buyuk/kucuk harf randomizer. Terim nasil
// girilirse girilsin, her harf rastgele buyuk/kucuk olabilir (her oturum farkli yazim varyasyonu).
// Turkce noktali/noktasiz i DOGRU cevrilir: Go unicode default 'i'->'I' ve 'I'->'i' Turkce'de
// YANLIS'tir (dogrusu 'i'->'İ', 'I'->'ı').

// trToUpper — Turkce-duyarli buyuk harf. unicode default 'i'->'I' YANLIS (Turkce'de 'İ' olmali).
func trToUpper(r rune) rune {
	switch r {
	case 'i':
		return 'İ' // noktali kucuk i -> noktali buyuk İ (U+0130)
	case 'ı':
		return 'I' // noktasiz kucuk ı -> noktasiz buyuk I (unicode ile ayni; acik hardening)
	}
	return unicode.ToUpper(r)
}

// trToLower — Turkce-duyarli kucuk harf. unicode default 'I'->'i' YANLIS (Turkce'de 'ı' olmali).
func trToLower(r rune) rune {
	switch r {
	case 'I':
		return 'ı' // noktasiz buyuk I -> noktasiz kucuk ı (U+0131)
	case 'İ':
		return 'i' // noktali buyuk İ -> noktali kucuk i (unicode ile ayni; acik hardening)
	}
	return unicode.ToLower(r)
}

// caseRandomizeOneIn — case randomizasyonunun PAYDASI (olasilik DEGIL): 1/10 -> %10.
// Aramalarin %90'i terimi YAZILDIGI hali aynen tasir, %10'u randomize edilir.
const caseRandomizeOneIn = 10

// maybeRandomizeCase — production giris noktasi: %10 ihtimalle terimi randomize eder, %90
// ihtimalle YAZILDIGI HALI aynen korur. Boylece oturumlarin cogu asil yazimi, azinligi farkli
// bir yazim varyasyonunu tasir. Cevrim basina TAM BIR KEZ cagrilir (worker.go /
// browserSearchURLPage), bu yuzden bir oturumun tum sayfalari ayni karari paylasir.
func maybeRandomizeCase(s string) string {
	if rand.Intn(caseRandomizeOneIn) == 0 {
		return randomizeCase(s)
	}
	return s
}

// randomizeCase — her harfi rastgele buyuk/kucuk (Turkce-duyarli). Non-harf degismez (upper==
// lower==kendisi). Production'da dogrudan DEGIL, maybeRandomizeCase uzerinden cagrilir (%10 kapi).
// Harf kapisi 50/50'dir; %10 yalniz terimin randomize-EDILME oranidir.
// math/rand global fonksiyonlari concurrent-safe; entropi Go >=1.20'nin otomatik seed'inden gelir
// (main.go'daki rand.Seed cagrisi go1.25'te no-op'tur: godebug randseednop).
// Rune-sayisi korunur (her rune -> tek rune).
func randomizeCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 2) // Turkce buyuk harf (İ, U+0130) UTF-8'de 2 bayt -> cikti genisleyebilir
	for _, r := range s {
		if rand.Intn(2) == 0 {
			b.WriteRune(trToUpper(r))
		} else {
			b.WriteRune(trToLower(r))
		}
	}
	return b.String()
}
