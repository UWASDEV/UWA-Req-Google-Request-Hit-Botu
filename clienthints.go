package main

import "strconv"

// clienthints.go — Chrome profillerinde Google origin isteklerine eklenen zengin
// client-hints. Yalniz HIGH-ENTROPY hint'ler + downlink/rtt eklenir; low-entropy trio
// (sec-ch-ua / sec-ch-ua-platform) libcurl-impersonate DLL DEFAULT'undan gelir
// (cift header olmasin). sec-ch-ua-mobile override edilir (DLL default chrome131_android
// ?0 verir; mobil profilde ?1 gerekir -> yerinde-override).
//
// Safari (iOS/macOS) client-hints DESTEKLEMEZ -> hicbir CH eklenmez.

// buildClientHints — profile+connection'dan sirali CH header listesi. Safari -> nil.
func buildClientHints(p Profile) []string {
	if !p.IsChrome {
		return nil
	}
	var h []string

	// sec-ch-ua-mobile: DLL default'u override (mobil/masaustu garantisi).
	if p.Mobile {
		h = append(h, "sec-ch-ua-mobile: ?1")
	} else {
		h = append(h, "sec-ch-ua-mobile: ?0")
	}

	// sec-ch-ua-platform: DLL default HER ZAMAN dogru DEGIL (bazi target'lar yanlis platform
	// verebilir -> UA ile platform celiskisi). CHPlatform ile override (curl slist override;
	// cift olmaz, mobile gibi).
	h = append(h, "sec-ch-ua-platform: \""+p.CHPlatform+"\"")

	// High-entropy (DLL default'ta YOK -> eklenir, cift olmaz).
	h = append(h, "sec-ch-ua-arch: \""+p.Model.Arch+"\"")
	h = append(h, "sec-ch-ua-bitness: \"64\"")
	h = append(h, "sec-ch-ua-full-version-list: "+p.Build.FullVerList)

	// sec-ch-ua-model: Android'de gercek model; digerlerinde "".
	if p.Platform == PlatformAndroid {
		h = append(h, "sec-ch-ua-model: \""+p.Model.Model+"\"")
	} else {
		h = append(h, "sec-ch-ua-model: \"\"")
	}

	h = append(h, "sec-ch-ua-platform-version: \""+p.Model.PlatformVersion+"\"")

	if p.IsWindows {
		h = append(h, "sec-ch-ua-wow64: ?0")
	}

	// sec-ch-ua-form-factors: Chrome 142'de eklendi (major>=142).
	if p.Build.Major >= 142 {
		h = append(h, "sec-ch-ua-form-factors: \""+p.Model.FormFactor+"\"")
	}

	// prefers-color-scheme: Chrome wire yalniz light/dark; light baskin.
	h = append(h, "sec-ch-prefers-color-scheme: light")

	// Network Information (downlink 1-ondalik <=10.0; rtt 50ms bucket).
	h = append(h, "downlink: "+strconv.FormatFloat(p.Conn.Downlink, 'f', 1, 64))
	h = append(h, "rtt: "+strconv.Itoa(p.Conn.RTT))

	return h
}
