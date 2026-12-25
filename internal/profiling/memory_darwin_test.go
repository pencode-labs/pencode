package profiling

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestProcessCPUTimeInNanoseconds(t *testing.T) {
	cpuTime := func() uint64 {
		var usage unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
			t.Fatal(err)
		}
		return uint64(usage.Utime.Nano() + usage.Stime.Nano())
	}
	before := cpuTime()
	p, _ := readMemory()
	after := cpuTime()
	if p.Error != "" || p.CPUTimeNS < before || p.CPUTimeNS > after {
		t.Fatalf("process CPU time outside [%d, %d] ns: %+v", before, after, p)
	}
}
