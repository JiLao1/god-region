package media

import "syscall"

// diskFree reports free bytes on the filesystem holding path.
//
// On Linux and macOS both expose this through Statfs; the platform difference
// is only in the field widths, which the conversion below normalises.
func diskFree(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
