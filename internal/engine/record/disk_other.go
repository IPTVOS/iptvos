//go:build !(linux || darwin || freebsd)

package record

import "errors"

// DiskUsage is not measured on this system: the store does not record.
func DiskUsage(string) (Usage, error) {
	return Usage{}, errors.New("record: disk usage not supported on this system")
}
