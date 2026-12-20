package psl

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"assistant/internal/platform"
	"assistant/pkg/utils"
)

const (
	procKillGrace = 3 * time.Second
	procKillWait  = time.Second
)

type managedProc struct {
	name     string
	cmd      *exec.Cmd
	done     chan struct{}
	exited   atomic.Bool
	stopping atomic.Bool
}

var (
	bgMu         sync.Mutex
	bgProcs      = make(map[*managedProc]struct{})
	bgShutdownMu sync.Mutex
)

func StartBackgroundTasks(ctx context.Context) {
	cfg := GetConfig()
	if cfg.Background.Enabled {
		startDaemon(ctx, cfg.Background.Procs)
	}
	startWallpaper(ctx)
}

func startDaemon(ctx context.Context, procs []BackgroundProc) {
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		// One-shot commands (e.g. xset) are executed once per service run; they
		// are not processes to keep alive, so they must not be re-checked with
		// pgrep on every tick.
		oneshotDone := make(map[string]bool)
		// Names whose command is not installed: report once instead of trying
		// (and failing) every tick forever.
		missing := make(map[string]bool)
		for {
			if ctx.Err() != nil {
				stopAllBackgroundProcs(context.Background())
				return
			}
			pruneManagedProcs()
			for _, p := range procs {
				if ctx.Err() != nil {
					break
				}
				if p.OneShot && oneshotDone[p.Name] {
					continue
				}
				if !p.OneShot && isRunning(p.Name) {
					continue
				}
				if p.Precursor != "" && !isRunning(p.Precursor) {
					continue
				}
				if missing[p.Name] {
					continue
				}
				if bin := commandBinary(p.Command); bin != "" {
					if _, err := exec.LookPath(bin); err != nil {
						GetLogger().WithField("proc", p.Name).Warnf("proc command not found, skipping: %s", bin)
						missing[p.Name] = true
						continue
					}
				}
				if p.OneShot {
					if err := runOneshot(ctx, p.Command); err != nil {
						GetLogger().WithError(err).WithField("proc", p.Name).Warn("run oneshot proc failed")
					} else {
						GetLogger().WithField("proc", p.Name).Info("ran oneshot proc")
					}
					oneshotDone[p.Name] = true
					continue
				}
				if _, err := startManagedProc(ctx, p.Name, p.Command); err != nil {
					GetLogger().WithError(err).WithField("proc", p.Name).Warn("start proc failed")
					continue
				}
				GetLogger().WithField("proc", p.Name).Info("started proc")
			}
			select {
			case <-ctx.Done():
				stopAllBackgroundProcs(context.Background())
				return
			case <-ticker.C:
			}
		}
	}()
}

// startManagedProc starts a daemon in its own process group so shutdown can
// terminate the whole tree instead of leaving orphaned children behind.
func startManagedProc(ctx context.Context, name, command string) (*managedProc, error) {
	cmd, err := buildCommand(ctx, command, false)
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp := &managedProc{name: name, cmd: cmd, done: make(chan struct{})}
	bgMu.Lock()
	bgProcs[mp] = struct{}{}
	bgMu.Unlock()
	go waitManagedProc(ctx, mp)
	return mp, nil
}

func waitManagedProc(ctx context.Context, mp *managedProc) {
	err := mp.cmd.Wait()
	mp.exited.Store(true)
	close(mp.done)
	if !processGroupAlive(mp.cmd) {
		removeManagedProc(mp)
	}
	if err != nil && !mp.stopping.Load() && ctx.Err() == nil {
		if logger := GetLogger(); logger != nil {
			logger.WithError(err).WithField("proc", mp.name).Warn("proc exited")
		}
	}
}

func removeManagedProc(mp *managedProc) {
	bgMu.Lock()
	delete(bgProcs, mp)
	bgMu.Unlock()
}

func pruneManagedProcs() {
	bgMu.Lock()
	for mp := range bgProcs {
		if mp.exited.Load() && !processGroupAlive(mp.cmd) {
			delete(bgProcs, mp)
		}
	}
	bgMu.Unlock()
}

func runOneshot(ctx context.Context, command string) error {
	cmd, err := buildCommand(ctx, command, true)
	if err != nil {
		return err
	}
	return cmd.Run()
}

// buildCommand prepares a command for direct execution without shell
// backgrounding. Commands that need shell expansion still go through bash, but
// stay in the foreground so their process group remains supervised.
func buildCommand(ctx context.Context, command string, withContext bool) (*exec.Cmd, error) {
	c := normalizeCommand(command)
	if c == "" {
		return nil, errors.New("empty command")
	}
	var name string
	var args []string
	if needsShell(c) {
		name, args = "bash", []string{"-c", c}
	} else {
		fields := strings.Fields(c)
		name, args = fields[0], fields[1:]
	}
	if withContext {
		cmd := exec.CommandContext(ctx, name, args...)
		configureProcessGroup(cmd)
		cmd.Cancel = func() error { return signalTerminate(cmd) }
		cmd.WaitDelay = procKillGrace
		return cmd, nil
	}
	cmd := exec.Command(name, args...)
	configureProcessGroup(cmd)
	return cmd, nil
}

func normalizeCommand(command string) string {
	c := strings.TrimSpace(command)
	for strings.HasSuffix(c, "&") && !strings.HasSuffix(c, "&&") {
		c = strings.TrimSpace(strings.TrimSuffix(c, "&"))
	}
	return c
}

func needsShell(command string) bool {
	return strings.ContainsAny(command, "|&;<>()$`\\\"'*?[]{}!~#\n")
}

// stopAllBackgroundProcs terminates every tracked process group: SIGTERM
// first, then SIGKILL for groups that outlive the grace period.
func stopAllBackgroundProcs(ctx context.Context) {
	bgShutdownMu.Lock()
	defer bgShutdownMu.Unlock()

	bgMu.Lock()
	procs := make([]*managedProc, 0, len(bgProcs))
	for mp := range bgProcs {
		procs = append(procs, mp)
	}
	bgMu.Unlock()
	if len(procs) == 0 {
		return
	}

	grace := procKillGrace
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < grace {
			grace = remaining
		}
	}
	for _, mp := range procs {
		mp.stopping.Store(true)
		if mp.cmd != nil && mp.cmd.Process != nil {
			_ = signalTerminate(mp.cmd)
		}
	}
	remaining := waitManagedDone(procs, grace)
	// Always signal the whole group: the leader may have exited while a child
	// daemon in the same group is still alive.
	for _, mp := range procs {
		if processGroupAlive(mp.cmd) {
			_ = signalKill(mp.cmd)
		}
	}
	if len(remaining) > 0 {
		waitManagedDone(remaining, procKillWait)
	}
	for _, mp := range procs {
		if !processGroupAlive(mp.cmd) {
			removeManagedProc(mp)
		}
	}
}

func waitManagedDone(procs []*managedProc, timeout time.Duration) []*managedProc {
	if len(procs) == 0 {
		return nil
	}
	remaining := append([]*managedProc(nil), procs...)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for len(remaining) > 0 {
		select {
		case <-deadline.C:
			return remaining
		case <-ticker.C:
			next := remaining[:0]
			for _, mp := range remaining {
				select {
				case <-mp.done:
				default:
					next = append(next, mp)
				}
			}
			remaining = next
		}
	}
	return nil
}

func isRunning(name string) bool {
	if name == "" {
		return false
	}
	if running, ok := osProcessRunning(name); ok {
		return running
	}
	return utils.ProcessRunning(name)
}

// commandBinary returns the executable of a shell command (first field), used
// to detect commands that are not installed.
func commandBinary(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func startWallpaper(ctx context.Context) {
	go func() {
		dir := GetConfig().Settings.DirWallpaper
		if dir == "" {
			return
		}
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			for _, pic := range wallpaperFiles(dir) {
				select {
				case <-ctx.Done():
					return
				default:
				}
				if err := platform.Get().SetWallpaper(pic); err != nil {
					GetLogger().WithError(err).WithField("picture", pic).Warn("set wallpaper failed")
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// wallpaperFiles returns the supported image files in dir, newest behaviour
// compatible with the previous *.JPG-only glob but covering common extensions.
func wallpaperFiles(dir string) []string {
	var files []string
	for _, pattern := range []string{"*.jpg", "*.jpeg", "*.png", "*.JPG", "*.JPEG", "*.PNG"} {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			continue
		}
		files = append(files, matches...)
	}
	return files
}
