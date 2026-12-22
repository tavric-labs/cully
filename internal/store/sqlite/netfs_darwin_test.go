package sqlite

import "testing"

func TestNetworkFSNames(t *testing.T) {
	for _, name := range []string{"nfs", "smbfs"} {
		if !networkFSName(name) {
			t.Errorf("%s not recognized", name)
		}
	}
	for _, name := range []string{"apfs", "hfs", ""} {
		if networkFSName(name) {
			t.Errorf("%s treated as a network filesystem", name)
		}
	}
}
