//go:build !linux

package main

// denyEnvironRead does nothing off Linux: there is no /proc to read.
func denyEnvironRead() error { return nil }
