//go:build darwin

package platform

/*
#include <libproc.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc_info.h>

static int term_process_cwd(int pid, char **out) {
	struct proc_vnodepathinfo info;
	int n = proc_pidinfo(pid, PROC_PIDVNODEPATHINFO, 0, &info, sizeof(info));
	if (n <= 0) {
		return 0;
	}
	*out = strdup(info.pvi_cdir.vip_path);
	return *out != NULL;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// ProcessCWD returns the current working directory of a process. It is used to
// inherit the focused pane's shell directory without requiring shell
// integration.
func ProcessCWD(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("platform: invalid pid %d", pid)
	}
	var out *C.char
	ok := C.term_process_cwd(C.int(pid), &out) //nolint:gocritic // cgo call is misread as a comparison
	if ok == 0 {
		return "", fmt.Errorf("platform: cwd unavailable for pid %d", pid)
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out), nil
}
