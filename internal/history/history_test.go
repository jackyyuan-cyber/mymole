package history

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestRecordAndMoleOpLogSync(t *testing.T) {
	home := t.TempDir()
	entries, err := Record(home, nil, Entry{
		When:      time.Now(),
		Module:    "clean",
		Action:    "深度清理",
		Detail:    "test run",
		Count:     3,
		Bytes:     2048,
		Permanent: true,
	})
	if err != nil || len(entries) != 1 {
		t.Fatalf("record: %+v %v", entries, err)
	}
	loaded, err := Load(home)
	if err != nil || len(loaded) != 1 || loaded[0].Module != "clean" || loaded[0].Bytes != 2048 {
		t.Fatalf("load: %+v %v", loaded, err)
	}
	logBytes, err := os.ReadFile(MoleOpLogPath(home))
	if err != nil || !strings.Contains(string(logBytes), "[clean] 深度清理") {
		t.Fatalf("mole oplog missing or malformed: %q %v", string(logBytes), err)
	}
}
