//go:build !linux

package sqlite

func onNetworkFS(string) bool { return false }
