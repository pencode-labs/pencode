package output

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecords(t *testing.T) {
	var store Store
	var stream Stream
	c := store.Channel("Extension: codex")
	const first = "[Codex] 2026/12/28 11:40:41.327995 [DEBUG] 连接\r\n"
	_, _ = c.Write([]byte(first + "[WA"))
	stream.Read(c)
	old := slices.Collect(stream.Records)
	_, _ = c.Write([]byte("RN] 断开\n[ERROR] failed\n[INFO] error count=0\nplain"))
	if !stream.Read(c) || stream.Read(c) {
		t.Fatal("stream revision did not settle")
	}
	rows := slices.Collect(stream.Records)
	if len(rows) != 5 || rows[1].Millis != old[1].Millis || rows[1].ID != old[1].ID || rows[1].ID != uint64(len(first)+1) {
		t.Fatalf("fragment lost position or timestamp: %+v", rows)
	}
	if rows[0].Raw != first || rows[0].Millis != time.Date(2026, 12, 28, 11, 40, 41, 327000000, time.Local).UnixMilli() {
		t.Fatalf("bad timestamp or original: %+v", rows[0])
	}
	for i, want := range []struct {
		level   Level
		message string
	}{{Debug, "连接"}, {Warn, "断开"}, {Error, "failed"}, {Info, "error count=0"}, {Info, "plain"}} {
		if rows[i].Level != want.level || rows[i].Message != want.message {
			t.Fatalf("record %d: %+v", i, rows[i])
		}
	}
	c.Clear()
	if !stream.Read(c) || len(slices.Collect(stream.Records)) != 0 {
		t.Fatal("clear left records")
	}
	shared := store.Channel("extensions")
	_, _ = shared.Write([]byte("[go] [WARN] tool unavailable\n[error] [INFO] ready\n[test] panic: oops"))
	stream.Read(shared)
	rows = slices.Collect(stream.Records)
	if rows[0].Level != Warn || rows[0].Message != "[go] tool unavailable" || rows[1].Level != Info || rows[1].Message != "[error] ready" || rows[2].Level != Error {
		t.Fatalf("shared stream: %+v", rows)
	}
}

func TestStreamRing(t *testing.T) {
	var store Store
	c := store.Channel("test")
	var stream Stream
	_, _ = c.Write([]byte(strings.Repeat("x", Capacity-8) + "\n[WARN] "))
	stream.Read(c)
	old := slices.Collect(stream.Records)[1]
	_, _ = c.Write([]byte("one\n[ERROR] two\n"))
	stream.Read(c)
	rows := slices.Collect(stream.Records)
	if len(rows) != 3 || rows[1].ID != old.ID || rows[1].Millis != old.Millis || rows[1].Level != Warn || rows[2].Level != Error {
		t.Fatal("ring lost a retained line")
	}
	_, _ = c.Write([]byte(strings.Repeat("a", Capacity*2)))
	stream.Read(c)
	if len(stream.stamps) != 1 || len(stream.Text) != Capacity {
		t.Fatal("large write kept stale timestamps")
	}
	if n := testing.AllocsPerRun(100, func() {
		stream.Read(c)
		for range stream.Records {
		}
	}); n != 0 {
		t.Fatalf("warm reads allocated %g", n)
	}
}
