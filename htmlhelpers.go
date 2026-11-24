package main

// htmlhelpers.go — SERP HTML ayrıştırma için küçük saf yardımcılar (anchor/attr/URL çözme).

import (
	"strings"

	"golang.org/x/net/html"
)

// attrOf — n düğümünde (case-insensitive) name attribute'unun değeri + var-mı.
func attrOf(n *html.Node, name string) (string, bool) {
	if n == nil {
		return "", false
	}
	name = strings.ToLower(name)
	for _, a := range n.Attr {
		if strings.ToLower(a.Key) == name {
			return a.Val, true
		}
	}
	return "", false
}

// rawAnchorHref — href | data-href | data-url (ilk boş-olmayan).
func rawAnchorHref(a *html.Node) string {
	for _, k := range []string{"href", "data-href", "data-url"} {
		if v, ok := attrOf(a, k); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// hexv — tek hex karakterin değeri (0-15), geçersizse -1.
func hexv(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// pctDecode — yüzde-kodlu (%XX) diziyi çözer.
func pctDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if h1, h2 := hexv(s[i+1]), hexv(s[i+2]); h1 >= 0 && h2 >= 0 {
				b.WriteByte(byte(h1<<4 | h2))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// deredirect — Google yönlendirme linkini (/url?, google.com/url?, /goto.php?) q|url|u
// parametresindeki gerçek hedefe çözer; sarmalayıcı değilse olduğu gibi döner.
func deredirect(s string) string {
	if strings.HasPrefix(s, "/url?") || strings.Contains(s, "google.com/url?") || strings.Contains(s, "/goto.php?") {
		q := s
		if i := strings.IndexByte(q, '?'); i >= 0 {
			q = q[i+1:]
		}
		for _, pair := range strings.Split(q, "&") {
			if kv := strings.SplitN(pair, "=", 2); len(kv) == 2 && (kv[0] == "q" || kv[0] == "url" || kv[0] == "u") {
				return pctDecode(kv[1])
			}
		}
	}
	return s
}
