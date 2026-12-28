//go:build linux && !gtk3

package main

func enableWebkitPopouts(uint) {}

func (d *Desktop) PopoutSupported() bool {
	return false
}
