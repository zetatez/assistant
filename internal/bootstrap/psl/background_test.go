//go:build unix

package psl

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNormalizeCommand(t *testing.T) {
	cases := map[string]string{
		"dwmblocks":        "dwmblocks",
		"picom &":          "picom",
		"  picom & & ":     "picom",
		"foo && bar":       "foo && bar",
		"dunst --config x": "dunst --config x",
	}
	for in, want := range cases {
		if got := normalizeCommand(in); got != want {
			t.Fatalf("normalizeCommand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildCommand(t *testing.T) {
	direct, err := buildCommand(context.Background(), "dwmblocks", false)
	if err != nil {
		t.Fatal(err)
	}
	if direct.Args[0] != "dwmblocks" || len(direct.Args) != 1 {
		t.Fatalf("direct args = %v", direct.Args)
	}

	shell, err := buildCommand(context.Background(), "picom --config ~/.config/picom/picom.conf", false)
	if err != nil {
		t.Fatal(err)
	}
	if shell.Args[0] != "bash" || shell.Args[1] != "-c" {
		t.Fatalf("shell args = %v", shell.Args)
	}
	if shell.SysProcAttr == nil || !shell.SysProcAttr.Setpgid {
		t.Fatal("shell command missing process group")
	}
}

func TestStopAllBackgroundProcsKillsGroup(t *testing.T) {
	if !procFS() {
		t.Skip("requires /proc")
	}
	mp, err := startManagedProc(context.Background(), "test-group", "bash -c 'sleep 30'")
	if err != nil {
		t.Fatal(err)
	}
	pgid := mp.cmd.Process.Pid
	if !groupHasNonZombie(pgid) {
		t.Fatal("process group not found before shutdown")
	}

	stopAllBackgroundProcs(context.Background())

	deadline := time.Now().Add(2 * time.Second)
	for groupHasNonZombie(pgid) {
		if time.Now().After(deadline) {
			t.Fatal("process group still alive after shutdown")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func procFS() bool {
	_, err := os.Stat("/proc")
	return err == nil
}

// groupHasNonZombie reports whether any live (non-zombie) process still
// belongs to pgid by reading the process group field of /proc/<pid>/stat.
func groupHasNonZombie(pgid int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() || !isPID(e.Name()) {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(stat)
		idx := strings.LastIndexByte(s, ')')
		if idx < 0 || idx+2 >= len(s) {
			continue
		}
		fields := strings.Fields(s[idx+2:])
		// fields[0]=state, [1]=ppid, [2]=pgrp
		if len(fields) < 3 || fields[0] == "Z" {
			continue
		}
		pgrp, err := strconv.Atoi(fields[2])
		if err == nil && pgrp == pgid {
			return true
		}
	}
	return false
}
