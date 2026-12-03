//go:build android && arm64 && cgo

package main

// #include <sys/system_properties.h>
// #include <string.h>
// static int translatedArm64(void) {
//     char abi[PROP_VALUE_MAX] = {0};
//     __system_property_get("ro.product.cpu.abi", abi);
//     return strcmp(abi, "x86_64") == 0 || strcmp(abi, "x86") == 0;
// }
import "C"
import "runtime"

func init() {
	// Native-bridge callback stacks can be invalid for Go's heap profiler.
	if C.translatedArm64() != 0 {
		runtime.MemProfileRate = 0
	}
}
