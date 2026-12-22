//go:build !linux && !darwin

package sqlite

func onNetworkFS(string) bool { return false }
