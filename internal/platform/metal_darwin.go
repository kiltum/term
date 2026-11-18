//go:build darwin

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Metal -framework CoreFoundation

#import <Metal/Metal.h>
#include <CoreFoundation/CoreFoundation.h>

static int term_metal_available(void) {
	@autoreleasepool {
		id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
		if (dev == nil) {
			return 0;
		}
		CFRelease((__bridge_retained CFTypeRef)dev);
		return 1;
	}
}
*/
import "C"

// MetalAvailable reports whether this machine can create a Metal device.
// Virtual machines without GPU passthrough report false; the UI then runs the
// OpenGL build (term-gl) instead.
func MetalAvailable() bool { return C.term_metal_available() != 0 }
