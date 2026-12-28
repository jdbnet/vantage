//go:build !linux && !darwin

package main

func enableWebkitPopouts(uint) {}

func (d *Desktop) PopoutSupported() bool {
	return false
}
