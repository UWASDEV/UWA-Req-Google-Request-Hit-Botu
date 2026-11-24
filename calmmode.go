package main

import (
	"fmt"
	"math"
	"sync/atomic"
	"time"
)

// calmmode.go — SAKIN MOD: otomasyon calisirken trafigi durdurmadan kademeli azaltma.
// Tiklaninca N=cnt.OK anlik alinir; hedef N daha basarili. Thread 30 dk'da cfg.Workers->5
// lineer azalir (worker-park gate); N'e ulasilinca (veya 30dk) 5'te sabit. DURDUR ayri.
// In-memory/kosum-scope. SERP-sim'e / doWorkerCycle'a DOKUNMAZ.

const (
	calmFloorThreads = 5
	calmRampNano     = int64(30 * time.Minute)
)

var (
	calmActive       atomic.Bool
	calmStartMono    atomic.Int64  // aktivasyonda time.Since(procStartMono) (monotonik ns)
	calmStartThreads atomic.Int64  // aktivasyonda cfg.Workers
	calmOKAtClick    atomic.Uint64 // aktivasyonda cnt.OK
	calmTargetExtra  atomic.Uint64 // = calmOKAtClick (N daha)
	calmSettled      atomic.Bool   // hedefe ulasildi -> emit-once
)

// activateCalmMode — CALM komutunda (stopWatcher) cagirilir. Idempotent. Param'lari ONCE,
// calmActive'i SON store et (seq-cst: worker calmActive=true gorunce param'lar hazir).
func activateCalmMode() {
	if calmActive.Load() {
		return
	}
	ok := atomic.LoadUint64(&cnt.OK)
	calmOKAtClick.Store(ok)
	calmTargetExtra.Store(ok)
	calmStartThreads.Store(int64(cfg.Workers))
	calmStartMono.Store(int64(time.Since(procStartMono)))
	calmSettled.Store(false)
	calmActive.Store(true) // SON
	emit(LogMsg{Type: "info", Message: fmt.Sprintf("Sakin moda geçildi: %d başarılı daha gönderilecek, thread 30 dk'da %d'e kademeli azalıyor.", ok, calmFloor())})
}

// calmFloor — taban thread: min(5, cfg.Workers).
func calmFloor() int {
	if cfg.Workers < calmFloorThreads {
		return cfg.Workers
	}
	return calmFloorThreads
}

// calmWorkerCount — SAF hesap (test edilebilir): additional>=target -> floor; degilse
// elapsed/ramp ile start->floor lineer. Clamp [floor, start].
func calmWorkerCount(startThreads, floor int, elapsedNano, rampNano int64, additional, targetExtra uint64) int {
	if additional >= targetExtra {
		return floor
	}
	if elapsedNano <= 0 {
		return startThreads
	}
	if elapsedNano >= rampNano {
		return floor
	}
	frac := float64(elapsedNano) / float64(rampNano)
	n := float64(startThreads) - float64(startThreads-floor)*frac
	r := int(math.Round(n))
	if r < floor {
		r = floor
	}
	if r > startThreads {
		r = startThreads
	}
	return r
}

// effectiveActiveWorkers — su an trafik uretebilecek worker sayisi. Sakin mod kapali ->
// cfg.Workers; acik -> ramp+hedef. Worker loop'ta workerID > bu ise park (idle).
// Hedefe ulasinca calmSettled CAS ile emit-once.
func effectiveActiveWorkers() int {
	if !calmActive.Load() {
		return cfg.Workers
	}
	floor := calmFloor()
	additional := atomic.LoadUint64(&cnt.OK) - calmOKAtClick.Load()
	target := calmTargetExtra.Load()
	if additional >= target {
		if calmSettled.CompareAndSwap(false, true) {
			emit(LogMsg{Type: "info", Message: fmt.Sprintf("Sakin mod hedefe ulaştı: thread %d'e sabitlendi.", floor)})
		}
		return floor
	}
	elapsed := int64(time.Since(procStartMono)) - calmStartMono.Load()
	return calmWorkerCount(int(calmStartThreads.Load()), floor, elapsed, calmRampNano, additional, target)
}
