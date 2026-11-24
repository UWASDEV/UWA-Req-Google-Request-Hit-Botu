package main

import (
	_ "embed"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/jchv/go-winloader"
)

// curl.go — libcurl-impersonate.dll EXE'NIN ICINE GOMULU (go:embed) ve calisma
// aninda go-winloader ile BELLEKTEN yuklenir (diske YAZILMAZ). curl-ca-bundle.crt
// de gomulu; TLS dogrulamasi CURLOPT_CAINFO_BLOB (bellek-ici CA) ile yapilir.
// CGO_ENABLED=0 korunur. Boylece engine.exe TEK DOSYA olarak dagitilir.

//go:embed assets/libcurl-impersonate.dll
var dllBytes []byte

//go:embed assets/curl-ca-bundle.crt
var caBundleBytes []byte

const (
	curlGlobalDefault = 3

	optURL                    = 10002
	optProxy                  = 10004
	optWriteData              = 10001
	optHTTPHeader             = 10023
	optWriteFunction          = 20011
	optHTTPGet                = 80
	optPost                   = 47
	optCopyPostFields         = 10165
	optPostFieldSize          = 60
	optFollowLocation         = 52
	optMaxRedirs              = 68
	optHTTPVersion            = 84
	optAcceptEncoding         = 10102
	optCAInfoBlob             = 40309 // CURLOPTTYPE_BLOB(40000)+309
	optCookieFile             = 10031
	optHTTPProxyTunnel        = 61
	optSuppressConnectHeaders = 265
	optTimeoutMs              = 155
	optShare                  = 10100 // CURLOPT_SHARE
	optHeaderFunction         = 20079 // CURLOPT_HEADERFUNCTION (CURLOPTTYPE_FUNCTIONPOINT 20000+79)
	optHeaderData             = 10029 // CURLOPT_HEADERDATA (CURLOPTTYPE_OBJECTPOINT 10000+29)

	infoResponseCode = 2097154
	httpVersion3Only = 31 // CURL_HTTP_VERSION_3ONLY (H3/QUIC). Uretimde KULLANILMIYOR.

	// Per-surum wire-parmak-izi override'lari (curl-impersonate eklentileri).
	// Motor bunlari VARSAYILAN OLARAK KULLANMAZ: curlReq.fp == nil ise tek bir setopt bile
	// cagrilmaz -> mevcut tel davranisi BAYT-AYNI kalir.
	optSSLCipherList          = 10083
	optStreamWeight           = 239
	optSSLECCurves            = 10298
	optSSLSigHashAlgs         = 11001
	optSSLEnableALPS          = 1002
	optSSLCertCompression     = 11003
	optSSLEnableTicket        = 1004
	optHTTP2PseudoHeaderOrder = 11005
	optHTTP2Settings          = 11006
	optSSLPermuteExtensions   = 1007
	optHTTP2WindowUpdate      = 1008
	optTLSGrease              = 1011
	optTLSExtensionOrder      = 11012
	optStreamExclusive        = 1013
	optTLSSignedCertTimestamp = 1015
	optTLSKeySharesLimit      = 1019
	optTLSUseNewALPSCodepoint = 1020
	optHTTP2NoPriority        = 1021
	httpVersion2TLS           = 4 // CURL_HTTP_VERSION_2TLS (H2-over-TLS, H1.1 fallback; Browser target-visit only)
	httpVersion1_1            = 2 // CURL_HTTP_VERSION_1_1 (TCP H1.1; YALNIZ tanı/ölçüm harness'i — üretimde çağıran YOK)
	curlBlobCopy              = 1

	// curl_share_setopt seçenekleri (CURLSHoption) + paylasilan veri tipleri.
	// IP-TUTARLILIK: bir worker turunun TUM istekleri (SERP GET + ping +
	// beacon'lar) ayni curl_share'i kullanir -> baglanti/DNS/SSL reuse -> AYNI cikis
	// IP. Rotating proxy'de impression (SERP) ile click (ping) ayni IP'den gider
	// (Google attribution icin sart).
	shareOptShare      = 1 // CURLSHOPT_SHARE
	shareOptUnshare    = 2 // CURLSHOPT_UNSHARE (kullanilmiyor)
	shareOptLockFunc   = 5 // CURLSHOPT_LOCKFUNC
	shareOptUnlockFunc = 6 // CURLSHOPT_UNLOCKFUNC
	lockDataDNS        = 2 // CURL_LOCK_DATA_DNS
	lockDataSSLSession = 3 // CURL_LOCK_DATA_SSL_SESSION
	lockDataConnect    = 5 // CURL_LOCK_DATA_CONNECT
)

// curl_blob { void *data; size_t len; unsigned int flags; }  (x64: 24 bayt)
type curlBlob struct {
	data   uintptr
	length uintptr
	flags  uint32
	_pad   uint32
}

var (
	curlOnce     sync.Once
	curlInitErr  error
	curlMod      winloader.Module
	pGlobalInit  winloader.Proc
	pEasyInit    winloader.Proc
	pEasySetopt  winloader.Proc
	pEasyPerform winloader.Proc
	pEasyGetinfo winloader.Proc
	pEasyCleanup winloader.Proc
	pImpersonate winloader.Proc
	pSlistAppend winloader.Proc
	pSlistFree   winloader.Proc
	pShareInit   winloader.Proc
	pShareSetopt winloader.Proc
	pShareClean  winloader.Proc
	caBlob       curlBlob // gomulu CA'ya isaret eder (BLOB_COPY: curl kopyalar)
)

// curl_share lock/unlock: paylasilan share'e es zamanli easy handle erisimi
// (tur-ici doClick+doPing paralel) icin curl LOCKFUNC/UNLOCKFUNC ister. Veri-tipi
// basina AYRI mutex (nested farkli-data lock deadlock etmesin: CONNECT icinde DNS
// gibi). Callback'ler GLOBAL (native host-fn); imza (share,data,access,user)/(share,data,user).
var shareMutexes [8]sync.Mutex

var shareLockCb = syscall.NewCallback(func(share, data, access, userptr uintptr) uintptr {
	if data < uintptr(len(shareMutexes)) {
		shareMutexes[data].Lock()
	}
	return 0
})

var shareUnlockCb = syscall.NewCallback(func(share, data, userptr uintptr) uintptr {
	if data < uintptr(len(shareMutexes)) {
		shareMutexes[data].Unlock()
	}
	return 0
})

// reqState — bir istegin write buffer'i + yanit Set-Cookie'leri; id ile eslesir (callback routing).
type reqState struct {
	body       []byte
	setCookies []string // yanit "Set-Cookie" header degerleri (gercek-tarayici jar ingest icin)
	location   string   // yanit "Location" header degeri (3xx; son gorulen kazanir). followRedirect:false'ta
	//                     302 hedefi burada iner (/goto -> gercek inis URL'i). followRedirect:true'da bos
	//                     olabilir (curl zinciri izler, son 2xx'te Location yok).
}

var (
	reqReg   sync.Map // uintptr(id) -> *reqState
	reqIDSeq uint64
)

// Callback'ler GLOBAL (per-request DEGIL). curl bunlari NATIVE host-fn olarak cagirir
// (uintptr args). Imza *byte -> go vet temiz.
var writeCb = syscall.NewCallback(func(ptr *byte, size, nmemb, userdata uintptr) uintptr {
	n := size * nmemb
	if v, ok := reqReg.Load(userdata); ok {
		st := v.(*reqState)
		st.body = append(st.body, unsafe.Slice(ptr, int(n))...)
	}
	return n
})

// headerCb — yanit header satirlarindan "Set-Cookie" DEGERINI yakalar (gercek-tarayici jar
// ingest). curl her header satirini AYRI cagirir (H2/H3 name kucuk-harf; sonda \r\n). Satiri
// ilk ':'ten bol; NAME "set-cookie" (case-insensitive) ise DEGERI (: sonrasi, trim) ekle.
// writeCb ile AYNI reqState (optHeaderData=optWriteData=id); tek transfer, tek thread -> yaris yok.
var headerCb = syscall.NewCallback(func(ptr *byte, size, nmemb, userdata uintptr) uintptr {
	n := size * nmemb
	if v, ok := reqReg.Load(userdata); ok {
		applyRespHeaderLine(v.(*reqState), string(unsafe.Slice(ptr, int(n))))
	}
	return n
})

// applyRespHeaderLine — tek bir yanit header satirini reqState'e isle (saf; cevrimdisi test
// edilebilir). curl her satiri AYRI cagirir (H2/H3 name kucuk-harf; sonda \r\n). ilk ':'ten bol:
//   - "set-cookie" -> bos olmayan degeri setCookies'e ekle (gercek-tarayici jar ingest).
//   - "location"   -> degeri location'a yaz (3xx; son gorulen kazanir). /goto GET'inde
//     (followRedirect:false) gercek inis URL'i; followRedirect:true zincirinde son hop'un degeri.
func applyRespHeaderLine(st *reqState, line string) {
	i := strings.IndexByte(line, ':')
	if i <= 0 {
		return
	}
	name := strings.TrimSpace(line[:i])
	val := strings.Trim(line[i+1:], " \t\r\n")
	if strings.EqualFold(name, "set-cookie") {
		if val != "" {
			st.setCookies = append(st.setCookies, val)
		}
	} else if strings.EqualFold(name, "location") {
		st.location = val
	}
}

// initCurl — gomulu DLL'i BELLEKTEN yukle + sembolleri coz + global init (bir kez).
func initCurl() error {
	curlOnce.Do(func() {
		mod, err := winloader.LoadFromMemory(dllBytes)
		if err != nil {
			// Jenerik: UI/binary'ye motor-ici marka/mekanizma sizdirma (log hijyeni).
			curlInitErr = fmt.Errorf("ag motoru baslatilamadi")
			return
		}
		curlMod = mod
		get := func(name string) winloader.Proc {
			p := mod.Proc(name)
			if p == nil && curlInitErr == nil {
				curlInitErr = fmt.Errorf("ag motoru baslatilamadi")
			}
			return p
		}
		pGlobalInit = get("curl_global_init")
		pEasyInit = get("curl_easy_init")
		pEasySetopt = get("curl_easy_setopt")
		pEasyPerform = get("curl_easy_perform")
		pEasyGetinfo = get("curl_easy_getinfo")
		pEasyCleanup = get("curl_easy_cleanup")
		pImpersonate = get("curl_easy_impersonate")
		pSlistAppend = get("curl_slist_append")
		pSlistFree = get("curl_slist_free_all")
		pShareInit = get("curl_share_init")
		pShareSetopt = get("curl_share_setopt")
		pShareClean = get("curl_share_cleanup")
		if curlInitErr != nil {
			return
		}
		if len(caBundleBytes) == 0 {
			curlInitErr = fmt.Errorf("ag motoru baslatilamadi")
			return
		}
		caBlob = curlBlob{
			data:   uintptr(unsafe.Pointer(&caBundleBytes[0])),
			length: uintptr(len(caBundleBytes)),
			flags:  curlBlobCopy,
		}
		// NOT: H3 feature-gate (curl_version string-oku) KALDIRILDI — winloader Call() donusu
		// uintptr->unsafe.Pointer'i go vet "unsafe.Pointer misuse" ile reddediyor (0-vet-uyari
		// disiplini). H3-yoksa H3ONLY istegi zaten fail-loud doner (curlDo perform hatasi).
		// Ek init-gate gereksiz.
		pGlobalInit.Call(curlGlobalDefault)
	})
	return curlInitErr
}

// wireFP — gercek Chrome'dan YAKALANMIS TLS/H2 parmak izi. DLL'in gomulu profili zamanla
// gercek Chrome'dan sapabilir (or. post-quantum X25519MLKEM768 anahtar paylasimi); bu yapi
// gomulu profilin uzerine gercek degerleri bindirir. nil => hicbir override YOK.
type wireFP struct {
	ciphers                string
	curves                 string
	sigHashes              string
	certCompression        string
	extensionOrder         string
	http2Settings          string
	http2PseudoHeaderOrder string
	keySharesLimit         int
	http2WindowUpdate      int
	sessionTicket          bool
	grease                 bool
	alps                   bool
	useNewALPSCodepoint    bool
	signedCertTimestamps   bool
	permuteExtensions      bool
	http2NoPriority        bool
}

type curlReq struct {
	url            string
	proxy          string   // socks5h://user:pass@host:port (UDP/H3-only); "" => fail-closed
	impersonate    string   // chrome131_android | safari184_ios ...
	uaOverride     string   // "" ise impersonate default UA
	acceptEnc      string   // per-target; "" => "gzip, deflate, br, zstd"
	headers        []string // SIRALI "k: v" override/ekleme
	body           []byte
	isPost         bool
	followRedirect bool
	timeoutMs      int
	share          uintptr // worker-turu curl_share (0 = paylasim yok); IP-tutarlilik
	// httpVersion: 0 = default (bu build'de H2-over-TLS, TCP). 2 = H2-over-TLS (H1.1 fallback),
	// Browser hedef-ziyaretinde ayrica acikca kullanilir. 1 = H1.1 (yalniz tani harness'i). UDP yok.
	httpVersion int
	// fp — wire-parmak-izi override'i. nil (uretim varsayilani) => DLL gomulu profili aynen.
	fp *wireFP
}

type curlResp struct {
	status     int
	body       []byte
	setCookies []string // yanit Set-Cookie degerleri (gercek-tarayici jar ingest)
	location   string   // yanit Location header (3xx). followRedirect:false'ta 302 hedefi. Cogu cagiran okumaz.
}

// curlDoFn — TEST DIKISI. Tiklama/ziyaret yollari (doClickLoc, visitTargetH2) buradan gecer ki
// cevrimdisi tam-tur testi ag olmadan curlReq'i yakalayip sentetik yanit dondurebilsin. Prod'da
// curlDo'ya isaret eder (davranis degismez). SERP GET / beacon / ping KENDI dikislerini
// (getFn / emitBeaconSequenceFn) kullanir; onlar bu dikisten GECMEZ.
var curlDoFn = curlDo

// curlDo — impersonate + istek. FAIL-CLOSED: proxy yoksa asla direkt baglanma.
// curlRCHook — YALNIZ TANI seam'i: curl_easy_perform rc != 0 oldugunda tetiklenir.
// Prod'da nil; hata metni degismez, rc hicbir cikti kanalina yazilmaz.
var curlRCHook func(rc uint64, url string, isPost bool)

func curlDo(r curlReq) (curlResp, error) {
	if strings.TrimSpace(r.proxy) == "" {
		// Jenerik: "fail-closed/yerel DNS" mekanizma detayi UI/binary'ye sizmasin.
		return curlResp{}, fmt.Errorf("proxy gerekli")
	}
	if err := initCurl(); err != nil {
		return curlResp{}, err
	}
	h, _, _ := pEasyInit.Call()
	if h == 0 {
		return curlResp{}, fmt.Errorf("istek baslatilamadi")
	}
	defer pEasyCleanup.Call(h)

	// GC: uint64 arg'lar pointer'i GC'den gizler -> *byte'lari perform'a kadar canli tut.
	var keep []*byte
	ptrOf := func(b *byte) uint64 { return uint64(uintptr(unsafe.Pointer(b))) }
	setStr := func(opt int, s string) {
		b, _ := syscall.BytePtrFromString(s)
		keep = append(keep, b)
		pEasySetopt.Call(h, uint64(opt), ptrOf(b))
	}
	setLong := func(opt int, v uint64) {
		pEasySetopt.Call(h, uint64(opt), v)
	}

	// impersonate ONCE — rc!=0 fail-loud.
	tb, _ := syscall.BytePtrFromString(r.impersonate)
	keep = append(keep, tb)
	rc, _, _ := pImpersonate.Call(h, ptrOf(tb), 1)
	if rc != 0 {
		// Jenerik: impersonate hedefi (chrome146 vb.) + rc UI/binary'ye sizmasin.
		return curlResp{}, fmt.Errorf("ag motoru profil hatasi")
	}

	setStr(optProxy, r.proxy)
	setLong(optHTTPProxyTunnel, 1)
	setLong(optSuppressConnectHeaders, 1)
	// Worker-turu curl_share: baglanti/DNS/SSL reuse -> tur-ici tum istekler AYNI
	// cikis IP (rotating proxy'de impression==click IP; IP-tutarlilik).
	if r.share != 0 {
		pEasySetopt.Call(h, uint64(optShare), uint64(r.share))
	}
	// CAINFO_BLOB: bellek-ici CA (gomulu). curl BLOB_COPY ile kopyalar.
	pEasySetopt.Call(h, uint64(optCAInfoBlob), uint64(uintptr(unsafe.Pointer(&caBlob))))
	setStr(optCookieFile, "")
	setStr(optURL, r.url)

	var postBuf []byte
	if r.isPost {
		setLong(optPost, 1)
		setLong(optPostFieldSize, uint64(len(r.body)))
		postBuf = make([]byte, len(r.body)+1)
		copy(postBuf, r.body)
		pEasySetopt.Call(h, uint64(optCopyPostFields), uint64(uintptr(unsafe.Pointer(&postBuf[0]))))
	} else {
		setLong(optHTTPGet, 1)
	}

	if r.followRedirect {
		setLong(optFollowLocation, 1)
		setLong(optMaxRedirs, 3)
	} else {
		setLong(optFollowLocation, 0)
		setLong(optMaxRedirs, 0)
	}
	// H2-ONLY BUILD: UDP/QUIC KALDIRILDI. Varsayilan H2-over-TLS (TCP, H1.1 fallback). Sebep:
	// QUIC/UDP proxy/ag yolunda sik koptugu icin H3-only transport SERP ulasimini dusurebiliyor;
	// H2/TCP her kosulda ulasir. Parmak-izi acisindan kucuk sapma (gercek Chrome Google'a H3
	// konusur) bilincli kabul.
	hv := uint64(httpVersion2TLS) // H2-over-TLS (TCP); UDP yok
	if r.httpVersion == 1 {
		hv = httpVersion1_1 // TCP H1.1 — YALNIZ tanı/ölçüm harness'i
	}
	// NOT: r.httpVersion == 2 de H2TLS'tir (default ile ayni); ayri dal gereksiz. Uretim yolu
	// H3 kurmaz.
	setLong(optHTTPVersion, hv)
	enc := r.acceptEnc
	if enc == "" {
		enc = "gzip, deflate, br, zstd"
	}
	setStr(optAcceptEncoding, enc)
	if r.timeoutMs > 0 {
		setLong(optTimeoutMs, uint64(r.timeoutMs))
	}

	// header slist (impersonate default'larinin USTUNE). curl_slist_append KOPYALAR.
	var slist uint64
	appendHdr := func(s string) {
		b, _ := syscall.BytePtrFromString(s)
		r2, _, _ := pSlistAppend.Call(slist, ptrOf(b))
		slist = r2
		runtime.KeepAlive(b)
	}
	if r.uaOverride != "" {
		appendHdr("User-Agent: " + r.uaOverride)
	}
	for _, hd := range r.headers {
		appendHdr(hd)
	}
	if slist != 0 {
		setLong(optHTTPHeader, slist)
		defer pSlistFree.Call(slist)
	}

	// callback routing (per-request id)
	id := atomic.AddUint64(&reqIDSeq, 1)
	st := &reqState{}
	reqReg.Store(uintptr(id), st)
	defer reqReg.Delete(uintptr(id))
	// WIRE-PARMAK-IZI OVERRIDE (yalniz fp verilmisse).
	if r.fp != nil {
		b2l := func(b bool) uint64 {
			if b {
				return 1
			}
			return 0
		}
		if r.fp.ciphers != "" {
			setStr(optSSLCipherList, r.fp.ciphers)
		}
		if r.fp.curves != "" {
			setStr(optSSLECCurves, r.fp.curves)
		}
		if r.fp.sigHashes != "" {
			setStr(optSSLSigHashAlgs, r.fp.sigHashes)
		}
		if r.fp.certCompression != "" {
			setStr(optSSLCertCompression, r.fp.certCompression)
		}
		if r.fp.extensionOrder != "" {
			setStr(optTLSExtensionOrder, r.fp.extensionOrder)
		}
		setLong(optTLSKeySharesLimit, uint64(r.fp.keySharesLimit))
		setLong(optSSLEnableTicket, b2l(r.fp.sessionTicket))
		setLong(optTLSGrease, b2l(r.fp.grease))
		setLong(optSSLEnableALPS, b2l(r.fp.alps))
		setLong(optTLSUseNewALPSCodepoint, b2l(r.fp.useNewALPSCodepoint))
		setLong(optTLSSignedCertTimestamp, b2l(r.fp.signedCertTimestamps))
		setLong(optSSLPermuteExtensions, b2l(r.fp.permuteExtensions))
		if r.fp.http2Settings != "" {
			setStr(optHTTP2Settings, r.fp.http2Settings)
		}
		setLong(optHTTP2WindowUpdate, uint64(r.fp.http2WindowUpdate))
		if r.fp.http2PseudoHeaderOrder != "" {
			setStr(optHTTP2PseudoHeaderOrder, r.fp.http2PseudoHeaderOrder)
		}
		setLong(optHTTP2NoPriority, b2l(r.fp.http2NoPriority))
	}

	setLong(optWriteFunction, uint64(writeCb))
	setLong(optWriteData, id)
	// Yanit header callback'i (Set-Cookie yakalama; AYNI id -> ayni reqState).
	setLong(optHeaderFunction, uint64(headerCb))
	setLong(optHeaderData, id)

	rp, _, _ := pEasyPerform.Call(h)
	runtime.KeepAlive(keep)
	runtime.KeepAlive(postBuf)
	if rp != 0 {
		// TANI KANCASI: prod'da nil (hicbir yere sizmaz); yalniz livetest teshisleri kurar.
		// Gerekli cunku asagidaki jenerik mesaj rc'yi tamamen gizliyor ve transport hatasinin
		// KOK NEDENI (timeout mu, connect mi, QUIC mi) uretimde gorunmez oluyor.
		if h := curlRCHook; h != nil {
			h(uint64(rp), r.url, r.isPost)
		}
		// Jenerik: curl perform rc kodu UI/binary'ye sizmasin (baglanti/timeout).
		return curlResp{}, fmt.Errorf("baglanti hatasi")
	}

	var code int32
	pEasyGetinfo.Call(h, uint64(infoResponseCode), uint64(uintptr(unsafe.Pointer(&code))))

	return curlResp{status: int(code), body: st.body, setCookies: st.setCookies, location: st.location}, nil
}

// newShare — worker-turu curl_share olustur (CONNECT+DNS+SSL paylasimi + lock cb).
// Turdaki tum curlDo'lar bu share'i kullanirsa baglanti reuse -> AYNI cikis IP
// (IP-tutarlilik). Hata durumunda 0 doner (paylasimsiz devam; fail-open).
func newShare() uintptr {
	if err := initCurl(); err != nil || pShareInit == nil {
		return 0
	}
	sh, _, _ := pShareInit.Call()
	if sh == 0 {
		return 0
	}
	// Lock/unlock cb'ler ONCE (es zamanli easy-handle erisimi icin).
	pShareSetopt.Call(sh, uint64(shareOptLockFunc), uint64(shareLockCb))
	pShareSetopt.Call(sh, uint64(shareOptUnlockFunc), uint64(shareUnlockCb))
	// Paylasilacak veri tipleri: baglanti (ANA — ayni IP), DNS, SSL session.
	pShareSetopt.Call(sh, uint64(shareOptShare), uint64(lockDataConnect))
	pShareSetopt.Call(sh, uint64(shareOptShare), uint64(lockDataDNS))
	pShareSetopt.Call(sh, uint64(shareOptShare), uint64(lockDataSSLSession))
	return uintptr(sh)
}

// freeShare — worker-turu share'i serbest birak (tur sonu). Once tum easy handle'lar
// bitmis olmali (curlDo defer cleanup ile garanti).
func freeShare(sh uintptr) {
	if sh != 0 && pShareClean != nil {
		pShareClean.Call(uint64(sh))
	}
}
