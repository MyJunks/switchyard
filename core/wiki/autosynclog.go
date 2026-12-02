package wiki

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const journalLines = 2000

// Keep existing WikiPedik log history at the same path.
func autosyncLogPath(home string) string {
	return filepath.Join(home, ".cache", "hq", "routines.log")
}

// LogAutosync records one line about WikiPedik background work.
func LogAutosync(format string, args ...any) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	line := fmt.Sprintf("%s [wiki] %s\n",
		time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))

	path := autosyncLogPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = file.WriteString(line)
	_ = file.Close()

	trimJournal(path)
}

// LastAutosync returns the latest WikiPedik log line.
func LastAutosync() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(autosyncLogPath(home))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		if strings.Contains(lines[index], "[wiki]") {
			return lines[index]
		}
	}
	return ""
}

// trimJournal keeps the log bounded. An unattended writer with no ceiling
// eventually becomes the problem it was meant to reveal.
func trimJournal(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) <= journalLines {
		return
	}
	kept := strings.Join(lines[len(lines)-journalLines:], "\n") + "\n"
	_ = os.WriteFile(path, []byte(kept), 0o644)
}
