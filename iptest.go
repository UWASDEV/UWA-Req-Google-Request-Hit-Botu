package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// runIPTest — proxy listesindeki her proxy ile https://api.ipify.org cagirir ve
// gercek dis IP'yi loglar. Direkt (proxysiz) cagri yok: yerel DNS + direkt egress
// sizinti olurdu, tum istekler proxy uzerinden gider.
func runIPTest() {
	emit(LogMsg{Type: "info", Message: "Bağlantı testi başladı."})

	maxTest := len(cfg.ProxyList)
	if maxTest > 10 {
		maxTest = 10
		emit(LogMsg{Type: "info", Message: fmt.Sprintf("İlk %d bağlantı test edilecek.", maxTest)})
	}

	okCount, failCount := 0, 0
	for i := 0; i < maxTest; i++ {
		proxyStr := cfg.ProxyList[i]
		normalized, err := parseProxy(proxyStr)
		if err != nil {
			// Bağlantı detayı (host/kullanıcı) KULLANICIYA gösterilmez (kısıt: socks/udp/host asla).
			emit(LogMsg{Type: "warn", Message: fmt.Sprintf("[%d] Bağlantı doğrulanamadı.", i+1)})
			failCount++
			continue
		}
		ip, err := fetchIP(normalized)
		if err != nil {
			emit(LogMsg{Type: "fail", Message: fmt.Sprintf("[%d] Bağlanamadı.", i+1)})
			failCount++
			continue
		}
		emit(LogMsg{Type: "info", Message: fmt.Sprintf("[%d] Çıkış IP: %s", i+1, ip)})
		okCount++
	}
	emit(LogMsg{Type: "info", Message: fmt.Sprintf("Bağlantı testi tamamlandı — çalışan: %d, başarısız: %d.", okCount, failCount)})
}

// fetchIP — verilen (normalize edilmis) proxy URL'i ile api.ipify.org'a istek atip
// donen IP'yi getirir. Proxy ZORUNLU (proxysiz cagri yok). HTTPS hedef + HTTP proxy
// => CONNECT ile hedef proxy-tarafinda cozulur (yerel DNS yok).
func fetchIP(proxyURL string) (string, error) {
	pu, err := url.Parse(proxyURL)
	if err != nil {
		return "", err
	}
	tr := &http.Transport{
		Proxy:               http.ProxyURL(pu),
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
	}
	c := &http.Client{Transport: tr, Timeout: 15 * time.Second}

	resp, err := c.Get("https://api.ipify.org?format=text")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// maskProxy — log'ta sifreyi gizle: user:pass@host:port -> user:***@host:port
func maskProxy(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "http://")
	p = strings.TrimPrefix(p, "https://")
	at := strings.Index(p, "@")
	if at < 0 {
		return p
	}
	cred := p[:at]
	rest := p[at:]
	colon := strings.Index(cred, ":")
	if colon < 0 {
		return p
	}
	return cred[:colon] + ":***" + rest
}
