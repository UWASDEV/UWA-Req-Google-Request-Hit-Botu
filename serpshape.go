package main

import (
	"strings"

	"golang.org/x/net/html"
)

// serpshape.go — YENI GOOGLE SERP BICIMININ ORTAK CEKIRDEGI.
//
// Google organik sonuclari
//     <a href="/url?...&url=https://HEDEF">          (hedef OKUNABILIR)
// bicimden
//     <a href="/goto?url=<OPAK TOKEN>" ping="...">   (hedef HICBIR YERDE YOK)
// bicimine tasidi; bu dosya yeni bicimi cozen ortak yordamlari tasir.
//
// PAKET YERLESIMI: bu yordamlari hem `package main` (parser.go/click.go) hem
// `package browser` (rank.go/dom_target.go) kullaniyor ve `package browser`,
// `package main`'i import edemez; bu yuzden ortak cekirdek burada durur.

// IsOpaqueWrapper — hedef adres TASIMAYAN Google sarmalayicisi.
//
// `/goto?url=<token>` — token base64url bir blob ([A-Za-z0-9-_]), ADRES DEGIL.
// deRedirectParam/deredirect ona ASLA uygulanmaz; uygulanirsa token'i "adres" sanar
// ve hostOf bos doner.
//
// HOST BAGI YOK (bilincli): `Contains(href, "/goto?url=")` ucuncu-taraf bir
// `https://example.com/goto?url=x` href'ini de sarmalayici sayar; yan fayda
// google.com.tr gibi ccTLD'leri de kapsamasi.
func IsOpaqueWrapper(href string) bool {
	return strings.HasPrefix(href, "/goto?") || strings.Contains(href, "/goto?url=")
}

// AnchorShownURL — anchor'in ALT AGACINDAKI ilk MUTLAK URL metin dugumu.
//
// Yeni SERP'te hedef adres href'te YOK; Google onu yalniz kullaniciya gosterilen <cite>
// metninde birakiyor:
//
//	<cite role="text">https://play.google.com<span role="text"> › details</span></cite>
//
// ILK metin dugumu SITE KOKUDUR; yol (" › details") IC ICE AYRI bir span'dedir. Ilk-dugum
// kurali kokun KENDISINI verir, kirpma/ayiklama GEREKMEZ.
//
// YALNIZ ANCHOR'IN KENDI ALT AGACI taranir; ebeveyn/kardes TARANMAZ. Ana sonucun cite'i
// anchor'in DISINDA `div.B6fmyf byrV5b Mg1HEd` icinde IKINCI KEZ tekrarlaniyor; disari tasan
// bir arama sitelink'e ana sonucun adresini yapistirirdi.
//
// Bulunamazsa "" -> o anchor aday DEGILDIR. Sitelink'ler boyle elenir.
func AnchorShownURL(n *html.Node) string {
	if n == nil {
		return ""
	}
	var out string
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if out != "" {
			return
		}
		if x.Type == html.TextNode {
			t := strings.TrimSpace(x.Data)
			if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
				if f := strings.Fields(t); len(f) > 0 {
					out = f[0]
					return
				}
			}
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
			if out != "" {
				return
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c)
		if out != "" {
			break
		}
	}
	return out
}
