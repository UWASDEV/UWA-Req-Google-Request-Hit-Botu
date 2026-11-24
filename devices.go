package main

// devices.go — cihaz/tarayici havuzu + market-weight dagilimi (yalniz UA + client-hints
// degerleri).
//
// KRITIK INVARIANT-1: her BrowserBuild.Major, o build'in impersonate Target'inin
// major'ina ESITTIR (per-version CURLOPT override yapilmaz; UA<->TLS drift'i yalniz bu
// esitlikle onlenir). sec-ch-ua degerleri libcurl-impersonate.dll'in GERCEK default'undan
// alinmistir -> DLL default ile birebir tutarli; full-version-list ayni GREASE/permutasyondan
// turetilir.

type Platform int

const (
	PlatformAndroid Platform = iota
	PlatformWindows
	PlatformIOS
	PlatformMac
)

type Engine int

const (
	EngineChrome Engine = iota
	EngineSafari
)

// BrowserBuild — bir tarayici surumu. Target impersonate hedefi (TLS/H2); Major UA
// major'i (Target major'ina ESIT). SecChUa/FullVerList yalniz Chrome'da kullanilir.
type BrowserBuild struct {
	Target        string // impersonate hedefi (chrome146, safari260_ios...)
	Major         int    // UA + sec-ch-ua major (== Target major)
	FullVersion   string // "146.0.7680.80" (Chrome full-version-list icin)
	SafariVersion string // "26.0" (Safari Version/ token; Chrome'da "")
	IOSPlatform   string // iOS UA "CPU iPhone OS <X>" ("26_0"); yalniz iOS
	IOSMobile     string // iOS UA "Mobile/<X>" ("22A3354"); yalniz iOS
	SecChUa       string // DLL default ile BIREBIR (Chrome); Safari'de ""
	FullVerList   string // sec-ch-ua-full-version-list (Chrome); Safari'de ""
	Year          string // x-browser-year benzeri (kullanilmiyor; referans)
	RecencyWeight int    // havuz-ici market-weight (yeni surum agirlikli)
}

// DeviceModel — bir cihaz. Model Android'de UA'ya girer (SM-S928B); iOS/desktop'ta "".
// PlatformVersion sec-ch-ua-platform-version. Arch sec-ch-ua-arch.
//
// ScreenW/ScreenH/DPR: CSS-px ekran + devicePixelRatio (CSS = round(fiziksel/dpr)). Yalniz
// Android'de doldurulur — cunku Android sec-ch-ua-model GERCEK cihazi ADLANDIRIR;
// beacon'daki client_204 dpr/biw/bih ile me= viewport'u O cihazin gercek ekraniyla
// TUTARLI olmali (Google CH-model <-> viewport capraz-kontrol edebilir; rastgele bant
// = bot tell). iOS/Windows/macOS model="" (generic) -> DPR 0 birakilir, viewportFor
// platform gercek-ekran tablosundan orneklem alir. (DPR>0 = Android ayirt edici.)
type DeviceModel struct {
	Model           string // Android model kodu; iOS/desktop ""
	PlatformVersion string // sec-ch-ua-platform-version ("14.0.0")
	Arch            string // sec-ch-ua-arch ("arm" | "x86")
	Mobile          bool   // sec-ch-ua-mobile
	FormFactor      string // sec-ch-ua-form-factors ("Mobile" | "Desktop")
	MarketWeight    int
	ScreenW         int     // CSS ekran genisligi (Android; generic'te 0)
	ScreenH         int     // CSS ekran yuksekligi (Android; generic'te 0)
	DPR             float64 // devicePixelRatio (Android gercek; generic'te 0)
}

// PlatformPool — bir platformun build + model havuzu + engine + platform-CH degerleri.
type PlatformPool struct {
	Platform     Platform
	Engine       Engine
	MarketWeight int    // PLATFORM_MARKET_SHARE (SSOT)
	SourceID     string // SERP sourceid (chrome-mobile | chrome | safari)
	AcceptEnc    string // per-engine accept-encoding
	CHPlatform   string // sec-ch-ua-platform ("Android"|"Windows"|"iOS"|"macOS")
	IsWindows    bool   // sec-ch-ua-wow64 gate
	Builds       []BrowserBuild
	Models       []DeviceModel
}

// --- Platform market share ---
// Android 45 / Windows 35 / iOS 18 / Mac 2 (toplam 100).

// --- Android Chrome (chrome131_android — DLL'deki tek modern Android hedefi) ---
var androidBuilds = []BrowserBuild{
	{
		Target: "chrome131_android", Major: 131, FullVersion: "131.0.6778.135",
		SecChUa:     `"Google Chrome";v="131", "Chromium";v="131", "Not_A Brand";v="24"`,
		FullVerList: `"Google Chrome";v="131.0.6778.135", "Chromium";v="131.0.6778.135", "Not_A Brand";v="24.0.0.0"`,
		Year:        "2024", RecencyWeight: 100,
	},
}

// Android cihaz modelleri (marketWeight ile). ScreenW/H/DPR: CSS=round(fiziksel/dpr); 4 model
// (SM-A546B/SM-S938B/23116PN5BC/2407FRK8EG) uretici-spec'inden turetildi (kardes-cihaz paneli).
var androidModels = []DeviceModel{
	{Model: "SM-S921B", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 14, ScreenW: 360, ScreenH: 780, DPR: 3},    // Galaxy S24  1080x2340
	{Model: "2312DRA50G", PlatformVersion: "13.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 13, ScreenW: 407, ScreenH: 904, DPR: 3},  // Redmi Note 13 Pro+ 1220x2712
	{Model: "SM-S911B", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 12, ScreenW: 360, ScreenH: 780, DPR: 3},    // Galaxy S23  1080x2340
	{Model: "SM-A356B", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 11, ScreenW: 360, ScreenH: 780, DPR: 3},    // Galaxy A35  1080x2340
	{Model: "SM-S928B", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 10, ScreenW: 384, ScreenH: 832, DPR: 3.75}, // Galaxy S24 Ultra 1440x3120
	{Model: "SM-A556B", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 10, ScreenW: 360, ScreenH: 780, DPR: 3},    // Galaxy A55  1080x2340
	{Model: "SM-A546B", PlatformVersion: "13.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 10, ScreenW: 360, ScreenH: 780, DPR: 3},    // Galaxy A54  1080x2340 (uretici-spec)
	{Model: "CPH2581", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 8, ScreenW: 480, ScreenH: 1056, DPR: 3},     // OnePlus 12  1440x3168
	{Model: "23127PN0CG", PlatformVersion: "13.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 8, ScreenW: 400, ScreenH: 890, DPR: 3},   // Xiaomi 14   1200x2670
	{Model: "SM-S938B", PlatformVersion: "15.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 8, ScreenW: 384, ScreenH: 832, DPR: 3.75},  // Galaxy S25 Ultra 1440x3120 (uretici-spec)
	{Model: "23116PN5BC", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 7, ScreenW: 407, ScreenH: 904, DPR: 3},   // Redmi Note 13 Pro 5G 1220x2712 (uretici-spec)
	{Model: "Pixel 8", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 6, ScreenW: 411, ScreenH: 914, DPR: 2.625},  // Pixel 8  1080x2400
	{Model: "Pixel 9", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 6, ScreenW: 411, ScreenH: 923, DPR: 2.625},  // Pixel 9  1080x2424
	{Model: "2407FRK8EG", PlatformVersion: "14.0.0", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 6, ScreenW: 360, ScreenH: 800, DPR: 3},   // Redmi Note 14 Pro 1080x2400 (uretici-spec)
}

// --- Windows Chrome (DLL: chrome146/145/142/136; sec-ch-ua DLL default ile birebir) ---
var windowsBuilds = []BrowserBuild{
	{
		Target: "chrome146", Major: 146, FullVersion: "146.0.7680.80",
		SecChUa:     `"Chromium";v="146", "Not-A.Brand";v="24", "Google Chrome";v="146"`,
		FullVerList: `"Chromium";v="146.0.7680.80", "Not-A.Brand";v="24.0.0.0", "Google Chrome";v="146.0.7680.80"`,
		Year:        "2026", RecencyWeight: 40,
	},
	{
		Target: "chrome145", Major: 145, FullVersion: "145.0.7632.159",
		SecChUa:     `"Not:A-Brand";v="99", "Google Chrome";v="145", "Chromium";v="145"`,
		FullVerList: `"Not:A-Brand";v="99.0.0.0", "Google Chrome";v="145.0.7632.159", "Chromium";v="145.0.7632.159"`,
		Year:        "2026", RecencyWeight: 30,
	},
	{
		Target: "chrome142", Major: 142, FullVersion: "142.0.7444.175",
		SecChUa:     `"Chromium";v="142", "Google Chrome";v="142", "Not_A Brand";v="99"`,
		FullVerList: `"Chromium";v="142.0.7444.175", "Google Chrome";v="142.0.7444.175", "Not_A Brand";v="99.0.0.0"`,
		Year:        "2026", RecencyWeight: 18,
	},
	{
		Target: "chrome136", Major: 136, FullVersion: "136.0.7103.114",
		SecChUa:     `"Chromium";v="136", "Google Chrome";v="136", "Not.A/Brand";v="99"`,
		FullVerList: `"Chromium";v="136.0.7103.114", "Google Chrome";v="136.0.7103.114", "Not.A/Brand";v="99.0.0.0"`,
		Year:        "2025", RecencyWeight: 12,
	},
}

// Windows "cihaz" modeli: model bos, arch x86; platform-version Win11(15) baskin + Win10(10).
var windowsModels = []DeviceModel{
	{Model: "", PlatformVersion: "15.0.0", Arch: "x86", Mobile: false, FormFactor: "Desktop", MarketWeight: 80},
	{Model: "", PlatformVersion: "10.0.0", Arch: "x86", Mobile: false, FormFactor: "Desktop", MarketWeight: 20},
}

// --- iOS Safari (DLL: safari260_ios/184_ios/180_ios; CH YOK) ---
var iosBuilds = []BrowserBuild{
	{
		Target: "safari260_ios", Major: 26, SafariVersion: "26.0",
		IOSPlatform: "26_0", IOSMobile: "23A5318b", Year: "2026", RecencyWeight: 55,
	},
	{
		Target: "safari184_ios", Major: 18, SafariVersion: "18.4",
		IOSPlatform: "18_4", IOSMobile: "22E240", Year: "2025", RecencyWeight: 30,
	},
	{
		Target: "safari180_ios", Major: 18, SafariVersion: "18.0",
		IOSPlatform: "18_0", IOSMobile: "22A3354", Year: "2024", RecencyWeight: 15,
	},
}

// iOS "cihaz": model bos (UA generic iPhone), CH yok -> tek generic.
var iosModels = []DeviceModel{
	{Model: "", PlatformVersion: "", Arch: "arm", Mobile: true, FormFactor: "Mobile", MarketWeight: 100},
}

// --- macOS Safari (DLL: safari260/2601/184; CH YOK) ---
var macBuilds = []BrowserBuild{
	{Target: "safari260", Major: 26, SafariVersion: "26.0", Year: "2026", RecencyWeight: 50},
	{Target: "safari2601", Major: 26, SafariVersion: "26.0.1", Year: "2026", RecencyWeight: 32},
	{Target: "safari184", Major: 18, SafariVersion: "18.4", Year: "2025", RecencyWeight: 18},
}

var macModels = []DeviceModel{
	{Model: "", PlatformVersion: "", Arch: "arm", Mobile: false, FormFactor: "Desktop", MarketWeight: 100},
}

// --- Platform havuzlari (market-weight SSOT: 45/35/18/2) ---
var platformPools = []PlatformPool{
	{
		Platform: PlatformAndroid, Engine: EngineChrome, MarketWeight: 45,
		SourceID: "chrome-mobile", AcceptEnc: "gzip, deflate, br, zstd",
		CHPlatform: "Android", Builds: androidBuilds, Models: androidModels,
	},
	{
		Platform: PlatformWindows, Engine: EngineChrome, MarketWeight: 35,
		SourceID: "chrome", AcceptEnc: "gzip, deflate, br, zstd",
		CHPlatform: "Windows", IsWindows: true, Builds: windowsBuilds, Models: windowsModels,
	},
	{
		Platform: PlatformIOS, Engine: EngineSafari, MarketWeight: 18,
		SourceID: "safari", AcceptEnc: "gzip, deflate, br",
		CHPlatform: "iOS", Builds: iosBuilds, Models: iosModels,
	},
	{
		Platform: PlatformMac, Engine: EngineSafari, MarketWeight: 2,
		SourceID: "safari", AcceptEnc: "gzip, deflate, br",
		CHPlatform: "macOS", Builds: macBuilds, Models: macModels,
	},
}

// activePools — UI cihaz/tarayici filtresi uygulanmis aktif havuz. Default: tum platformPools.
// applyProfileFilter (main.go, worker-spawn ONCESI tek yazim) set eder; worker'lar yalniz OKUR
// (Go memory-model: go-statement oncesi yazim goroutine'lerde gorunur -> race yok). Slice-header
// kopyasi; array MUTATE edilmez, yalniz reassign. SERP-sim'e dokunmaz.
var activePools = platformPools

// buildUA — platform + build + model'den UA string uretir (INVARIANT-1: major == build.Major).
func buildUA(pool PlatformPool, b BrowserBuild, m DeviceModel) string {
	switch pool.Platform {
	case PlatformAndroid:
		androidVer := androidMajorFromPV(m.PlatformVersion) // "14.0.0" -> "14"
		return "Mozilla/5.0 (Linux; Android " + androidVer + "; " + m.Model +
			") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + itoa(b.Major) +
			".0.0.0 Mobile Safari/537.36"
	case PlatformWindows:
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/" + itoa(b.Major) + ".0.0.0 Safari/537.36"
	case PlatformIOS:
		return "Mozilla/5.0 (iPhone; CPU iPhone OS " + b.IOSPlatform +
			" like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/" +
			b.SafariVersion + " Mobile/" + b.IOSMobile + " Safari/604.1"
	case PlatformMac:
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 " +
			"(KHTML, like Gecko) Version/" + b.SafariVersion + " Safari/605.1.15"
	}
	return ""
}

// androidMajorFromPV — "14.0.0" -> "14" (UA Android surum token'i).
func androidMajorFromPV(pv string) string {
	for i := 0; i < len(pv); i++ {
		if pv[i] == '.' {
			return pv[:i]
		}
	}
	return pv
}

// itoa — kucuk int -> string (strconv import'suz, hot-path degil).
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
