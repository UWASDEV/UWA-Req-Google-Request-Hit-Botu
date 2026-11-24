package main

import "encoding/base64"

// obf.go — hassas/tanimlayici SAF-EMIT string'lerini XOR+base64 ile gizler, ikili
// uzerinde `strings` bunlari acik gostermesin. YAPISAL obfuscation DEGIL (yalniz veri +
// kucuk decode fonksiyonu) -> Windows Defender'i TETIKLEMEZ. YALNIZ emit()'e giden
// mesajlarda kullanilir; KARSILASTIRMA string'i (parser blok-tespiti "unusual traffic"
// vb.) ASLA obfuscate edilmez (tespit-yolu bozulmasin).
var obfKey = []byte{0x5b, 0x2e, 0xa7, 0x13, 0x9c, 0x40, 0x6d, 0xf1}

func deob(enc string) string {
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	for i := range b {
		b[i] ^= obfKey[i%len(obfKey)]
	}
	return string(b)
}
