//go:build !windows && !linux && !darwin

package folders

// readDisks knows of none here, so nothing is searched.
func readDisks() disks { return disks{} }
