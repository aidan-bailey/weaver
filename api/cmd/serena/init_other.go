//go:build !linux

package main

// isInit is false off Linux: the service runs in a Linux container.
func isInit() bool { return false }

// initRun is never called off Linux.
func initRun([]string) int { return 1 }
