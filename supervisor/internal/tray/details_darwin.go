//go:build darwin

package tray

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
void supervisorDetails(const char *title, const char *details);
*/
import "C"
import "unsafe"

// ShowDetails hands the already bounded presentation to the AppKit event loop.
func ShowDetails(title, details string) {
	t, d := C.CString(title), C.CString(details)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(d))
	C.supervisorDetails(t, d)
}
