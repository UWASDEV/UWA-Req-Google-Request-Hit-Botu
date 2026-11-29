Google'da kafaya alan premium sürüm için iletişime geçin: https://t.me/uwasdev



# UWA Req: Google Request Hit Botu

**Request tabanlı Google Hit Botu** — tarayıcı çalıştırmadan, saf HTTP/2 istekleriyle
Google arama sonuçlarında (SERP) organik sonucu bulup organik tıklamayı simüle eden,
Go ile yazılmış kompakt bir referans motoru.

> **UWA Req: Google Request Hit Botu**, yöntemi göstermek için eğitim ve araştırma
> amacıyla yayımlanmıştır: gerçek Chrome TLS / HTTP-2 parmak izi (curl-impersonate),
> çerez havuzu, SERP ayrıştırma ve organik tıklama beacon dizisi. GUI, lisanslama ve
> tarayıcı-otomasyonu katmanı içermez.

> İlgili konular: Google hit botu, request tabanlı hit botu, organik tıklama botu,
> SERP sıralama, curl-impersonate, TLS parmak izi, Chrome taklidi, HTTP/2, Go.

## Nasıl çalışır?

1. **Taşıma sadakati** — tüm istekler [`curl-impersonate`](https://github.com/lwthiker/curl-impersonate)
   üzerinden gider (DLL `go:embed` ile ikiliye gömülüdür); böylece TLS ClientHello ve
   HTTP/2 ayarları gerçek bir Chrome sürümüyle bayt-bayt aynıdır.
2. **Kimlik havuzu** — her tur rastgele bir proxy ve içe aktarım dizininden rastgele bir
   çerez dosyası seçip kısa ömürlü bir oturum kurar.
3. **SERP getir & ayrıştır** — standart 1. sayfa SERP'i HTTP/2 ile çeker; organik sonuç
   bloklarını ayrıştırır (reklam, "Bunlar da soruluyor" ve SERP modülleri sayılmaz —
   yalnız insan-görünür sonuç blokları).
4. **Organik tıklama** — hedef alan adı bulununca organik sonuç bağlantısını izler ve
   gerçek bir tarayıcının sonuç tıklamasında yolladığı davranışsal beacon dizisini yayar.
5. **Eşzamanlılık & tempo** — çok sayıda worker paralel çalışır (başlangıç yayılımı +
   tur-başı jitter); çalışırken trafiği kademeli azaltan bir "sakin mod" vardır.

## Derleme

Go 1.25+ ve Windows gerekir (gömülü taşıma DLL'i Windows içindir):

```bash
go build -o uwa-req.exe .
```

İkili kendi kendine yeter — `assets/` içindeki taşıma DLL'i ve CA paketi derleme
sırasında gömülür.

## Kullanım

Yapılandırma, **stdin**'in ilk satırında tek bir JSON nesnesi olarak okunur:

```bash
uwa-req.exe < config.json
```

Şablon için [`config.example.json`](config.example.json) dosyasına bakın. Çalışırken
motor stdin'den satır komutları okur:

- `STOP` — tüm worker'ları durdur ve çık.
- `CALM` — trafiği kademeli azalt.

Canlı istatistikler (toplam / başarılı / başarısız / saniyedeki hit) stdout'a NDJSON
olarak yazılır.

## Yapılandırma

| Alan          | Tip        | Açıklama |
|---------------|------------|----------|
| `sets`        | dizi       | `{ "keywords": [...], "domain": "..." }` hedefleri. Her tur rastgele bir kelime seçilir. |
| `keyword` / `domain` | string | `sets` boşken kullanılan tek-hedef kısayolu. |
| `proxyList`   | string[]   | Proxy listesi (`socks5://`, `http://` veya `host:port:user:pass`). Tur başına rastgele biri seçilir. |
| `cookieFile`  | string     | Oturum çekilecek çerez dosyalarının (JSON) bulunduğu dizin. |
| `workers`     | int        | Eşzamanlı worker sayısı. |
| `location`    | string     | ISO-3166 alpha-2 ülke kodu (`Accept-Language`'i belirler); varsayılan `tr`. |
| `debug`       | bool       | `outputDir/debug/` altına worker başına hata-ayıklama izi yazar. |
| `outputDir`   | string     | Çıktı dosyalarının yazılacağı dizin (varsayılan: ikilinin yanı). |

## Çıktı

`outputDir` altına (varsayılan: ikilinin yanı):

- `gonderilen.txt` — tamamlanan her tur için bir satır.
- `debug/` — `debug` açıkken worker başına izler.

## Sorumluluk Reddi

Bu kod yalnızca eğitim ve araştırma amaçlıdır. Etkileşime girdiğiniz hizmetlerin
kullanım koşullarına ve geçerli tüm yasalara uymaktan siz sorumlusunuz.

---

# UWA Req: Google Request Hit Bot (English)

**A request-based Google hit bot** — a compact Go reference engine that discovers an
organic Google-search (SERP) result and simulates an organic click using plain HTTP/2
requests, without driving a browser.

> Published as an educational / research example of **the method**: a real-Chrome
> TLS/HTTP-2 fingerprint (curl-impersonate), a cookie pool, SERP parsing, and the
> behavioural beacon sequence of an organic result click. No GUI, no licensing, no
> browser-automation layer. Windows-only (it embeds a `libcurl-impersonate` DLL).

> Keywords: Google hit bot, request-based hit bot, organic click bot, SERP ranking,
> curl-impersonate, TLS fingerprint, Chrome impersonation, HTTP/2, Go.

## How it works

1. **Transport fidelity** — all requests go out through
   [`curl-impersonate`](https://github.com/lwthiker/curl-impersonate) (the DLL is
   embedded with `go:embed`), so the TLS ClientHello and HTTP/2 settings match a real
   Chrome build byte-for-byte.
2. **Identity pool** — each cycle picks a random proxy and a random cookie file from the
   import directory, building one short-lived session.
3. **SERP fetch & parse** — it fetches the standard first-page SERP over HTTP/2 and parses
   the organic result blocks (ads, "People also ask", and SERP modules are skipped).
4. **Organic click** — when the target domain is found, it follows the organic result link
   and emits the same behavioural beacon sequence a real browser sends on a result click.
5. **Concurrency & pacing** — many workers run in parallel with start-stagger and per-cycle
   jitter; a "calm mode" can ramp traffic down at runtime.

## Build

Requires Go 1.25+ and a Windows target (the embedded transport DLL is Windows):

```bash
go build -o uwa-req.exe .
```

The binary is self-contained — the transport DLL and CA bundle in `assets/` are embedded
at build time.

## Run

Configuration is read as a single JSON object on the first line of **stdin**:

```bash
uwa-req.exe < config.json
```

See [`config.example.json`](config.example.json) for a template. While running, the engine
reads line commands on stdin: `STOP` (stop and exit) and `CALM` (ramp traffic down). Live
statistics are emitted as NDJSON on stdout.

## Configuration

| Field         | Type       | Description |
|---------------|------------|-------------|
| `sets`        | array      | `{ "keywords": [...], "domain": "..." }` targets; one keyword is picked at random per cycle. |
| `keyword` / `domain` | string | Single-target shorthand used when `sets` is empty. |
| `proxyList`   | string[]   | Proxies (`socks5://`, `http://`, or `host:port:user:pass`); one is chosen at random per cycle. |
| `cookieFile`  | string     | Directory of cookie files (JSON) to draw sessions from. |
| `workers`     | int        | Concurrent workers. |
| `location`    | string     | ISO-3166 alpha-2 country (drives `Accept-Language`); defaults to `tr`. |
| `debug`       | bool       | Write per-worker debug traces under `outputDir/debug/`. |
| `outputDir`   | string     | Where output files are written (defaults to the binary's directory). |

## Disclaimer

This code is provided for educational and research purposes only. You are responsible for
complying with the terms of service of any site you interact with and with all applicable
laws.
