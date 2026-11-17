//go:build !darwin && !linux

package transport

import "errors"

func peerUID(int) (uint32, error) {
	return 0, errors.New("transport: peer credentials are not supported on this platform")
}
