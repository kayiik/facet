//go:build !unix

package components

func isCrossDevice(error) bool { return false }
