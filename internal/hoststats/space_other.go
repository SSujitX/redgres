//go:build !linux

package hoststats

func spaceOf(string) (space, bool) { return space{}, false }
