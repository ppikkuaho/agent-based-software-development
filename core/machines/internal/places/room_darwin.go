package places

/*
#include <mach/mach.h>

// ticks gives the time that all processors together have spent since the start of
// the Mac, at work and in all. The numbers begin again at 0 after some weeks.
static int ticks(unsigned *busy, unsigned *all) {
	static mach_port_t host;
	if (!host) host = mach_host_self();
	host_cpu_load_info_data_t load;
	mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
	int failed = host_statistics(host, HOST_CPU_LOAD_INFO, (host_info_t)&load, &count);
	*busy = load.cpu_ticks[CPU_STATE_USER] + load.cpu_ticks[CPU_STATE_SYSTEM] + load.cpu_ticks[CPU_STATE_NICE];
	*all = *busy + load.cpu_ticks[CPU_STATE_IDLE];
	return failed;
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

// inUse has the processors in use during the last five seconds, by whomever, as a
// float64, and nothing before it is known. The load would not do: macOS counts more
// in it than what computes.
var inUse atomic.Value

// measure keeps inUse up to date. It goes on by itself, because the first who wants a
// place after an hour has to know how it is now, not how the hour was.
func measure() {
	go func() {
		var busy, all C.uint
		for known := false; ; time.Sleep(5 * time.Second) {
			var newBusy, newAll C.uint
			if failed := C.ticks(&newBusy, &newAll); failed != 0 {
				panic(fmt.Sprint("host_statistics: ", failed))
			}
			if known && newAll != all {
				inUse.Store(float64(newBusy-busy) / float64(newAll-all) * float64(runtime.NumCPU()))
			}
			busy, all, known = newBusy, newAll, true
		}
	}()
}

// full says why no copy can begin now that needs so many processors, when our copies
// here have been given ours and percent of this Mac is to stay free. Empty: it can.
func full(percent, ours, needs int) string {
	used, known := inUse.Load().(float64)
	memory, err := syscall.SysctlUint32("kern.memorystatus_level") // percent that is free
	switch {
	case err != nil:
		return "how much memory is free: " + err.Error()
	case !known:
		return "this Mac is being measured"
	case max(used, float64(ours))+float64(needs) > float64(runtime.NumCPU()*(100-percent))/100:
		return fmt.Sprintf("this Mac has less than %d processors left beside the %d percent to stay free", needs, percent)
	case int(memory) < percent+3:
		return fmt.Sprintf("this Mac has too little memory left beside the %d percent to stay free", percent)
	}
	return ""
}
