//go:build darwin && cgo && teams_live

package main

/*
#include <stdlib.h>
#include <stdint.h>
void testAttach(uintptr_t handle, const char *probe, const char *network);
char *testAction(const char *operation, const char *argument);
*/
import "C"

import (
	"unsafe"
)

func testAttach(handle uintptr) {
	probe, network := C.CString(script("probe.js")), C.CString(networkScript())
	defer C.free(unsafe.Pointer(probe))
	defer C.free(unsafe.Pointer(network))
	C.testAttach(C.uintptr_t(handle), probe, network)
}

func testAction(operation, argument string) string {
	op, arg := C.CString(operation), C.CString(argument)
	defer C.free(unsafe.Pointer(op))
	defer C.free(unsafe.Pointer(arg))
	result := C.testAction(op, arg)
	defer C.free(unsafe.Pointer(result))
	return C.GoString(result)
}
