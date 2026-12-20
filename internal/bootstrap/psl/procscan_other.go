//go:build !linux

package psl

func osProcessRunning(name string) (running bool, ok bool) {
	return false, false
}
