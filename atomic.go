package main

import "sync/atomic"

// atomicBool is a tiny helper so that main.go stays dependency-free.
type atomicBool struct{ v atomic.Bool }

func (a *atomicBool) Store(b bool) { a.v.Store(b) }
func (a *atomicBool) Load() bool   { return a.v.Load() }
