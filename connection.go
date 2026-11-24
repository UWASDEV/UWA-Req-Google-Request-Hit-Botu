package main

import (
	"math"
	"math/rand"
)

// connection.go — dinamik RTT/downlink. Senaryo tabanli, yuvarlak-olmayan degerler. Tur-basi
// (per-profil) random uretilir; yalniz Chrome profillerinde client-hints olarak emit edilir
// (Safari NetInfo yok).
//
// KRITIK CAP: gercek Chrome navigator.connection.downlink degeri 10.0 Mbps'e cap'lenir
// (kMaxDownlinkMbps=10) -> emit edilen downlink DAIMA min(x, 10.0). rtt cap yok, 50ms bucket.

// ConnProfile — bir profilin baglanti CH degerleri.
type ConnProfile struct {
	Downlink float64 // Mbps, 1 ondalik, <=10.0
	RTT      int     // ms, 50 bucket
}

type connScenario struct {
	weight         int
	dlMin, dlMax   float64
	rttMin, rttMax int
}

// Mobil senaryolar (share 30/35/20/5/10) — 5G / 4G_FAST / 4G_MEDIUM / 3G / WIFI.
var mobileScenarios = []connScenario{
	{weight: 30, dlMin: 20.0, dlMax: 50.0, rttMin: 30, rttMax: 60}, // 5G
	{weight: 35, dlMin: 8.0, dlMax: 20.0, rttMin: 50, rttMax: 100}, // 4G_FAST
	{weight: 20, dlMin: 3.0, dlMax: 8.0, rttMin: 80, rttMax: 150},  // 4G_MEDIUM
	{weight: 5, dlMin: 1.5, dlMax: 3.0, rttMin: 150, rttMax: 300},  // 3G
	{weight: 10, dlMin: 5.0, dlMax: 10.0, rttMin: 40, rttMax: 100}, // WIFI
}

// Masaustu senaryolar (share 55/25/20) — WIFI_FAST / WIFI_MEDIUM / ETHERNET.
var desktopScenarios = []connScenario{
	{weight: 55, dlMin: 8.0, dlMax: 10.0, rttMin: 20, rttMax: 50}, // WIFI_FAST
	{weight: 25, dlMin: 5.0, dlMax: 8.0, rttMin: 40, rttMax: 80},  // WIFI_MEDIUM
	{weight: 20, dlMin: 9.0, dlMax: 10.0, rttMin: 15, rttMax: 40}, // ETHERNET
}

// genConnection — mobil/masaustu senaryo havuzundan rastgele (share-agirlikli) bir
// baglanti profili uretir. downlink 1-ondalik + min(x,10.0) cap; rtt 50ms bucket.
func genConnection(mobile bool) ConnProfile {
	scenarios := desktopScenarios
	if mobile {
		scenarios = mobileScenarios
	}
	s := pickScenario(scenarios)

	dl := s.dlMin + rand.Float64()*(s.dlMax-s.dlMin)
	dl = math.Round(dl*10) / 10 // 1 ondalik
	if dl > 10.0 {
		dl = 10.0 // Chrome kMaxDownlinkMbps cap
	}

	rttRaw := s.rttMin + rand.Intn(s.rttMax-s.rttMin+1)
	rtt := int(math.Round(float64(rttRaw)/50) * 50) // 50ms bucket
	if rtt < 50 {
		rtt = 50 // Chrome NQE alt-tabani (0'a yuvarlanmasin)
	}

	return ConnProfile{Downlink: dl, RTT: rtt}
}

// pickScenario — share-agirlikli senaryo secimi.
func pickScenario(scenarios []connScenario) connScenario {
	total := 0
	for _, s := range scenarios {
		total += s.weight
	}
	r := rand.Intn(total)
	for _, s := range scenarios {
		r -= s.weight
		if r < 0 {
			return s
		}
	}
	return scenarios[len(scenarios)-1]
}
