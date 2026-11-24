package main

// headers.go — sec-ch-ua*/accept/accept-encoding artik curl-impersonate default'undan
// gelir (dogru). Burada yalnizca impersonate default'unun UZERINE override edilecek
// Accept-Language degerleri tutulur; per-istek override/ekleme listeleri search.go /
// click.go icinde sirali kurulur.

// chromeAcceptLanguage — GET/CLICK/PING/beacon icin Chrome wire baseline q-chain. UI "Lokasyon"
// secimine gore (cfg.Location -> locales.go) turetilir. Lokasyon yoksa/taninmazsa Turkiye'ye
// duser (tr-TR,tr;q=0.9,en-US;q=0.8,en;q=0.7). GET ve PING ayni q-chain'i kullanir.
func chromeAcceptLanguage() string { return activeLocale().acceptLanguage() }

// pingAcceptLanguage — PING icin (chromeAcceptLanguage ile ayni q-chain).
func pingAcceptLanguage() string { return chromeAcceptLanguage() }

// navAccept — ust-duzey navigasyon (form 'b' wrapper GET) Accept header'i, engine'e
// gore. Chrome: signed-exchange dahil; Safari (WebKit): signed-exchange YOK -> daha kisa.
// UA<->content-negotiation tutarliligi (Chrome Accept'i Safari UA'da SERP tarafindan
// flag'lenir).
func navAccept(p Profile) string {
	if p.IsChrome {
		return "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"
	}
	return "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
}
