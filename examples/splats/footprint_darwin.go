// Copyright (c) 2026 Neomantra Corp.

//go:build darwin && cgo

package main

/*
#include <mach/mach.h>
#include <stdint.h>

static uint64_t nt3d_phys_footprint(void) {
	task_vm_info_data_t info;
	mach_msg_type_number_t count = TASK_VM_INFO_COUNT;
	kern_return_t kr = task_info(mach_task_self(), TASK_VM_INFO, (task_info_t)&info, &count);
	if (kr != KERN_SUCCESS) {
		return 0;
	}
	return (uint64_t)info.phys_footprint;
}
*/
import "C"

import (
	"runtime"
	"runtime/debug"
)

// physFootprintMB reports the process's physical memory footprint in megabytes
// (Mach task_vm_info.phys_footprint: dirty anonymous pages plus Metal/IOKit
// allocations, the figure iOS jetsam enforces).
func physFootprintMB() float64 {
	b := uint64(C.nt3d_phys_footprint())
	if b == 0 {
		return 0
	}
	return float64(b) / (1 << 20)
}

func reclaimMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}
