package development

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

// Statfs omits reclaimable space. Use the same volume capacity as the
// macOS storage display, without assuming the run is on the home volume.
static int64_t importantCapacity(const char *dir) {
    CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)dir, strlen(dir), true);
    if (!url) return -1;
    CFTypeRef value = NULL;
    Boolean ok = CFURLCopyResourcePropertyForKey(url, kCFURLVolumeAvailableCapacityForImportantUsageKey, &value, NULL);
    CFRelease(url);
    if (!value) return -1;
    int64_t bytes = -1;
    if (!ok || CFGetTypeID(value) != CFNumberGetTypeID() ||
        !CFNumberGetValue((CFNumberRef)value, kCFNumberSInt64Type, &bytes)) bytes = -1;
    CFRelease(value);
    return bytes;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func importantSpace(dir string) (*int64, error) {
	path := C.CString(dir)
	defer C.free(unsafe.Pointer(path))
	n := int64(C.importantCapacity(path))
	if n < 0 {
		return nil, errors.New("macOS available capacity for important usage unavailable")
	}
	return &n, nil
}
