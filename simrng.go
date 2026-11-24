package main

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"math"
)

// simrng.go — seedable Mulberry32 PRNG. Bir beacon oturumu TEK seed'den kurulur ->
// tekrar-uretilebilir (seed logla, oturumu replay et) ama oturumlar-arasi bagimsiz
// (default taze yuksek-entropi seed). Kriptografik DEGIL; davranissal deger ornekleme
// icin. Carpma uint32 mod 2^32 aritmetigi ile yapilir.

type simRng struct {
	state uint32
	Seed  uint32
}

func newSimRng(seed uint32) *simRng {
	if seed == 0 {
		var b [4]byte
		_, _ = cryptorand.Read(b[:])
		seed = binary.LittleEndian.Uint32(b[:])
	}
	return &simRng{state: seed, Seed: seed}
}

// next — uniform float [0,1). Mulberry32 (uint32 aritmetigi).
func (r *simRng) next() float64 {
	r.state += 0x6d2b79f5
	t := r.state
	t = (t ^ (t >> 15)) * (t | 1)
	t = (t + (t^(t>>7))*(t|61)) ^ t
	return float64(t^(t>>14)) / 4294967296.0
}

// float — uniform [min,max).
func (r *simRng) float(min, max float64) float64 {
	lo, hi := math.Min(min, max), math.Max(min, max)
	return lo + r.next()*(hi-lo)
}

// intn — uniform integer [min,max] (inclusive).
func (r *simRng) intn(min, max int) int {
	lo, hi := min, max
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo + int(r.next()*float64(hi-lo+1))
}

// chance — p olasilikla true.
func (r *simRng) chance(p float64) bool { return r.next() < p }

// gaussian — merkezi-limit yaklasimi (3 uniform ort.), [min,max] icinde. Timing'ler
// mod etrafinda kumelensin diye (duz-uniform yerine).
func (r *simRng) gaussian(min, max float64) float64 {
	avg := (r.next() + r.next() + r.next()) / 3
	return min + avg*(max-min)
}

// bytes — n taze bayt (seed akisindan).
func (r *simRng) bytes(n int) []byte {
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = byte(r.next() * 256)
	}
	return out
}

// weightedItem — agirlikli secim ogesi.
type weightedItem[T any] struct {
	value  T
	weight int
}

// weightedPick — tamsayi agirlikli secim.
func weightedPick[T any](r *simRng, items []weightedItem[T]) T {
	total := 0
	for _, it := range items {
		total += it.weight
	}
	th := r.next() * float64(total)
	for _, it := range items {
		th -= float64(it.weight)
		if th < 0 {
			return it.value
		}
	}
	return items[len(items)-1].value
}
