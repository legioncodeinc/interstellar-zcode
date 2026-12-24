//go:build darwin

package tray

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
int supervisorChoose(const char *,const char *,const char *,const char *);
void supervisorDetails(const char *title, const char *details);
*/
import "C"
import (
	"strings"
	"unsafe"
)

// ShowDetails hands the already bounded presentation to the AppKit event loop.
func ShowDetails(title, details string) {
	t, d := C.CString(title), C.CString(details)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(d))
	C.supervisorDetails(t, d)
}

// Choose runs only from a tray action goroutine. AppKit owns all widgets.
func Choose(title, details, button string, choices []string) int {
	t, d, b, o := C.CString(title), C.CString(details), C.CString(button), C.CString(strings.Join(choices, "\n"))
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(d))
	defer C.free(unsafe.Pointer(b))
	defer C.free(unsafe.Pointer(o))
	return int(C.supervisorChoose(t, d, b, o))
}
