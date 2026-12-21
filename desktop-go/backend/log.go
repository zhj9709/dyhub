package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	dataDirOnce sync.Once
	dataDirVal  string
)

// DataDir 解析 data 目录：优先 DYHUB_DATA_DIR；否则仓库根（含 package.json）下的 data；
// 找不到仓库根时用可执行文件旁的 data。
func DataDir() string {
	dataDirOnce.Do(func() {
		if dir := os.Getenv("DYHUB_DATA_DIR"); dir != "" {
			dataDirVal = dir
			return
		}
		if cwd, err := os.Getwd(); err == nil {
			for dir := cwd; ; dir = filepath.Dir(dir) {
				if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
					dataDirVal = filepath.Join(dir, "data")
					return
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
			}
		}
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			for dir := exeDir; ; dir = filepath.Dir(dir) {
				if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
					dataDirVal = filepath.Join(dir, "data")
					return
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
			}
			dataDirVal = filepath.Join(exeDir, "data")
			return
		}
		dataDirVal = filepath.Join(".", "data")
	})
	return dataDirVal
}

func AccountsDir() string        { return filepath.Join(DataDir(), "accounts") }
func RoomsFile() string          { return filepath.Join(DataDir(), "rooms.json") }
func LoginProfileDir() string    { return filepath.Join(DataDir(), "login-profile") }
func UiSettingsFile() string     { return filepath.Join(DataDir(), "desktop-ui.json") }
func WindowSettingsFile() string { return filepath.Join(DataDir(), "desktop-window.json") }

var logMu sync.Mutex

// Log 写日志到 data/desktop.log，同时尽量写到 stderr（终端启动时可见）。
func Log(format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Fprintln(os.Stderr, line)
	path := filepath.Join(DataDir(), "desktop.log")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		_, _ = f.WriteString(line + "\n")
		_ = f.Close()
	}
}
