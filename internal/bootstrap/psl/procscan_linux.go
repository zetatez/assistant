//go:build linux

package psl

import (
	"os"
	"strings"
)

// osProcessRunning scans /proc for an exact process name match. It avoids
// spawning pgrep on every supervision tick. ok is false when /proc is
// unavailable, so callers can fall back to pgrep.
func osProcessRunning(name string) (running bool, ok bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, false
	}
	for _, e := range entries {
		if !e.IsDir() || !isPID(e.Name()) {
			continue
		}
		comm, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(comm)) != name {
			continue
		}
		if isZombie(e.Name()) {
			continue
		}
		return true, true
	}
	return false, true
}

func isPID(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isZombie(pid string) bool {
	stat, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return false
	}
	idx := strings.LastIndexByte(string(stat), ')')
	if idx < 0 || idx+2 >= len(stat) {
		return false
	}
	return stat[idx+2] == 'Z'
}
