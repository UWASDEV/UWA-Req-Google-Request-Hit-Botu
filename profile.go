package main

import (
	"math/rand"
	"regexp"
	"strings"
)

// profile.go — bir worker turunda kullanilacak kimlik. UA + client-hints + TLS/H2
// parmak izi curl-impersonate hedefinden gelir. Profil secimi RASTGELE DEGIL,
// market-weight'e gore: platform (PLATFORM_MARKET_SHARE) -> build (recency) -> model
// (marketWeight). UA<->TLS<->CH major'i her zaman ESIT (INVARIANT-1).

type Profile struct {
	Platform Platform
	Engine   Engine
	IsChrome bool // client-hints gate (Safari'de CH yok)
	Mobile   bool // sec-ch-ua-mobile

	Target     string // impersonate hedefi: chrome146 | safari260_ios ...
	SourceID   string // SERP sourceid: chrome-mobile | chrome | safari
	UAOverride string // her zaman dolu (buildUA veya uaList satiri)
	AcceptEnc  string // per-engine accept-encoding

	Build BrowserBuild
	Model DeviceModel
	Conn  ConnProfile // yalniz Chrome'da emit

	CHPlatform string // sec-ch-ua-platform degeri
	IsWindows  bool   // sec-ch-ua-wow64 gate
}

var (
	// uaMajorRe — UA'dan Chrome/Version major cikar.
	uaChromeRe  = regexp.MustCompile(`Chrome/(\d+)`)
	uaVersionRe = regexp.MustCompile(`Version/(\d+)`)
	// uaAndroidRe — "Android 14; SM-S928B)" -> ver=14, model=SM-S928B
	uaAndroidRe = regexp.MustCompile(`Android (\d+)[^;]*;\s*([^)]+)\)`)
)

// pickProfile — bir profil sec. uaList yuklendiyse UA'dan (INVARIANT-1 korumali)
// turet; degilse market-weight ile sec.
func pickProfile() Profile {
	if len(uaList) > 0 {
		ua := strings.TrimSpace(uaList[rand.Intn(len(uaList))])
		return profileFromUA(ua)
	}
	return profileWeighted()
}

// profileWeighted — iki-asamali market-weight secim: platform -> build -> model.
func profileWeighted() Profile {
	pool := activePools[weightedPoolIndex()]
	build := pool.Builds[weightedBuildIndex(pool.Builds)]
	model := pool.Models[weightedModelIndex(pool.Models)]
	return assembleProfile(pool, build, model, buildUA(pool, build, model))
}

// profileFromUA — uaList satirindan profil (INVARIANT-1 korumali). UA'dan platform +
// major parse edilir; o platform havuzunda EN YAKIN major build secilir. Major tam
// esitse UA verbatim (Chrome'da model/ver UA'dan); havuz-disi major ise UA template'ten
// build.Major ile URETILIR (UA-major normalizasyonu -> UA==TLS==CH). Boylece drift olmaz.
func profileFromUA(ua string) Profile {
	pool := poolForUA(ua)
	parsedMajor := majorFromUA(ua, pool.Engine)
	build := nearestBuild(pool.Builds, parsedMajor)

	// Model: Android'de UA'dan parse (verbatim tutarliligi); digerlerinde market-weight.
	model := pool.Models[weightedModelIndex(pool.Models)]
	if pool.Platform == PlatformAndroid {
		if m := uaAndroidRe.FindStringSubmatch(ua); len(m) >= 3 {
			model = DeviceModel{
				Model:           strings.TrimSpace(m[2]),
				PlatformVersion: m[1] + ".0.0",
				Arch:            "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 1,
			}
		}
	}

	var uaStr string
	if build.Major == parsedMajor {
		uaStr = ua // verbatim (major havuzda -> UA==TLS==CH)
	} else {
		uaStr = buildUA(pool, build, model) // normalize (UA major -> build.Major)
	}
	return assembleProfile(pool, build, model, uaStr)
}

// assembleProfile — pool+build+model+UA'dan Profile kurar (ortak son adim).
func assembleProfile(pool PlatformPool, build BrowserBuild, model DeviceModel, ua string) Profile {
	p := Profile{
		Platform:   pool.Platform,
		Engine:     pool.Engine,
		IsChrome:   pool.Engine == EngineChrome,
		Mobile:     model.Mobile,
		Target:     build.Target,
		SourceID:   pool.SourceID,
		UAOverride: ua,
		AcceptEnc:  pool.AcceptEnc,
		Build:      build,
		Model:      model,
		CHPlatform: pool.CHPlatform,
		IsWindows:  pool.IsWindows,
	}
	if p.IsChrome {
		p.Conn = genConnection(model.Mobile)
	}
	return p
}

// --- Agirlikli secim yardimcilari ---

func weightedPoolIndex() int {
	total := 0
	for _, p := range activePools {
		total += p.MarketWeight
	}
	r := rand.Intn(total)
	for i, p := range activePools {
		r -= p.MarketWeight
		if r < 0 {
			return i
		}
	}
	return len(activePools) - 1
}

func weightedBuildIndex(builds []BrowserBuild) int {
	total := 0
	for _, b := range builds {
		total += b.RecencyWeight
	}
	r := rand.Intn(total)
	for i, b := range builds {
		r -= b.RecencyWeight
		if r < 0 {
			return i
		}
	}
	return len(builds) - 1
}

func weightedModelIndex(models []DeviceModel) int {
	total := 0
	for _, m := range models {
		total += m.MarketWeight
	}
	r := rand.Intn(total)
	for i, m := range models {
		r -= m.MarketWeight
		if r < 0 {
			return i
		}
	}
	return len(models) - 1
}

// --- uaList parse yardimcilari ---

// poolForUA — UA'dan platform havuzu (Windows NT/Macintosh/iPhone-iPad/Android).
func poolForUA(ua string) PlatformPool {
	switch {
	case strings.Contains(ua, "Windows NT"):
		return poolByPlatform(PlatformWindows)
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad"):
		return poolByPlatform(PlatformIOS)
	case strings.Contains(ua, "Android"):
		return poolByPlatform(PlatformAndroid)
	case strings.Contains(ua, "Macintosh"):
		return poolByPlatform(PlatformMac)
	default:
		// Bilinmeyen -> Android (mobil-varsayilan).
		return poolByPlatform(PlatformAndroid)
	}
}

// poolByPlatform — UA-listesi yolu (profileFromUA) icin; activePools DEGIL platformPools
// kullanir. UA-file verilmediginde bu yol OLU; cihaz/tarayici filtresi yalniz market-weight
// (profileWeighted) yolunu etkiler. Bilincli kapsam.
func poolByPlatform(pl Platform) PlatformPool {
	for _, p := range platformPools {
		if p.Platform == pl {
			return p
		}
	}
	return platformPools[0]
}

// majorFromUA — UA'dan browser major (Chrome/NNN veya Version/NNN).
func majorFromUA(ua string, eng Engine) int {
	re := uaChromeRe
	if eng == EngineSafari {
		re = uaVersionRe
	}
	if m := re.FindStringSubmatch(ua); len(m) >= 2 {
		return atoiSafe(m[1])
	}
	return 0
}

// nearestBuild — havuzdaki major'a EN YAKIN build (mutlak fark; esitlikte yeni surum).
func nearestBuild(builds []BrowserBuild, major int) BrowserBuild {
	best := builds[0]
	bestDiff := absInt(best.Major - major)
	for _, b := range builds[1:] {
		d := absInt(b.Major - major)
		if d < bestDiff || (d == bestDiff && b.Major > best.Major) {
			best, bestDiff = b, d
		}
	}
	return best
}

func atoiSafe(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// UATipi — gonderilen.txt / log etiketi (platform + engine).
func (p Profile) UATipi() string {
	switch p.Platform {
	case PlatformAndroid:
		return "Android/Chrome"
	case PlatformWindows:
		return "Windows/Chrome"
	case PlatformIOS:
		return "iOS/Safari"
	case PlatformMac:
		return "macOS/Safari"
	}
	return "?"
}

// applyProfileFilter — UI cihaz(platform)+tarayici(engine) secimini activePools'a uygular.
// Bos/"random" liste = o eksende TUM degerler. Kesisim bossa FAIL-OPEN (tum havuz) — UI zaten
// gecersiz kombinasyonu engeller, bu yalniz savunma. Yalniz main() worker'lardan ONCE cagirir.
func applyProfileFilter(devices, browsers []string) {
	devSet := platformSetFromNames(devices)
	engSet := engineSetFromNames(browsers)
	var filtered []PlatformPool
	for _, p := range platformPools {
		if devSet[p.Platform] && engSet[p.Engine] {
			filtered = append(filtered, p)
		}
	}
	if len(filtered) == 0 {
		activePools = platformPools // fail-open
		return
	}
	activePools = filtered
}

// platformSetFromNames — "android/ios/windows/mac" adlarini Platform kumesine. Bos veya
// "random" iceriyorsa TUM platformlar. Bilinmeyen ad yok sayilir.
func platformSetFromNames(names []string) map[Platform]bool {
	all := map[Platform]bool{PlatformAndroid: true, PlatformWindows: true, PlatformIOS: true, PlatformMac: true}
	if len(names) == 0 {
		return all
	}
	m := map[Platform]bool{}
	for _, n := range names {
		switch strings.ToLower(strings.TrimSpace(n)) {
		case "random", "":
			return all
		case "android":
			m[PlatformAndroid] = true
		case "windows":
			m[PlatformWindows] = true
		case "ios":
			m[PlatformIOS] = true
		case "mac", "macos":
			m[PlatformMac] = true
		}
	}
	if len(m) == 0 {
		return all
	}
	return m
}

// engineSetFromNames — "chrome/safari" adlarini Engine kumesine (ayni bos/random=all mantigi).
func engineSetFromNames(names []string) map[Engine]bool {
	all := map[Engine]bool{EngineChrome: true, EngineSafari: true}
	if len(names) == 0 {
		return all
	}
	m := map[Engine]bool{}
	for _, n := range names {
		switch strings.ToLower(strings.TrimSpace(n)) {
		case "random", "":
			return all
		case "chrome":
			m[EngineChrome] = true
		case "safari":
			m[EngineSafari] = true
		}
	}
	if len(m) == 0 {
		return all
	}
	return m
}
