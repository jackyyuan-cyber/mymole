package history

import (
	"clearspace/internal/units"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const maxEntries = 200

// Entry records a single operation across any Clearspace / Mole module.
type Entry struct {
	When      time.Time `json:"When"`
	Module    string    `json:"Module,omitempty"`
	Action    string    `json:"Action"`
	Detail    string    `json:"Detail,omitempty"`
	Count     int       `json:"Count"`
	Bytes     int64     `json:"Bytes"`
	Issues    int       `json:"Issues"`
	Canceled  bool      `json:"Canceled"`
	Permanent bool      `json:"Permanent,omitempty"`
}

func JSONPath(home string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Roaming", "Clearspace", "history.json")
	}
	return filepath.Join(home, "Library", "Application Support", "Clearspace", "history.json")
}

func MoleOpLogPath(home string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Local", "Clearspace", "logs", "operations.log")
	}
	return filepath.Join(home, "Library", "Logs", "mole", "operations.log")
}

// Load reads structured history from disk. Missing file returns empty slice.
func Load(home string) ([]Entry, error) {
	b, err := os.ReadFile(JSONPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// Record prepends e, atomically writes Clearspace history.json, and best-effort appends
// a Mole CLI-compatible line to ~/Library/Logs/mole/operations.log unless MO_NO_OPLOG=1.
func Record(home string, existing []Entry, e Entry) ([]Entry, error) {
	if e.When.IsZero() {
		e.When = time.Now()
	}
	updated := append([]Entry{e}, existing...)
	if len(updated) > maxEntries {
		updated = updated[:maxEntries]
	}

	path := JSONPath(home)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return updated, err
	}
	f, err := os.CreateTemp(dir, ".history-*")
	if err != nil {
		return updated, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	encErr := json.NewEncoder(f).Encode(updated)
	closeErr := f.Close()
	if encErr != nil {
		return updated, encErr
	}
	if closeErr != nil {
		return updated, closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		return updated, err
	}

	if os.Getenv("MO_NO_OPLOG") != "1" {
		appendMoleLog(home, e)
	}
	return updated, nil
}

func appendMoleLog(home string, e Entry) {
	logPath := MoleOpLogPath(home)
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	mod := e.Module
	if mod == "" {
		mod = "clean"
	}
	status := "OK"
	if e.Canceled {
		status = "CANCELED"
	} else if e.Issues > 0 {
		status = fmt.Sprintf("PARTIAL(%d issues)", e.Issues)
	}
	line := fmt.Sprintf("[%s] [%s] %s | count=%d | size=%s | status=%s",
		e.When.Format("2006-01-02 15:04:05"), mod, e.Action, e.Count, units.BytesSI(e.Bytes), status)
	if e.Detail != "" {
		line += " | " + e.Detail
	}
	line += "\n"
	_, _ = f.WriteString(line)
}
