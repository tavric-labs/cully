package sqlite

import (
	"encoding/binary"
	"math"
)

// serializeFloat32 keeps sqlite-vec's little-endian float32 wire format independent
// of the Go bindings used to register the extension.
func serializeFloat32(vector []float32) ([]byte, error) {
	blob := make([]byte, 4*len(vector))
	for i, value := range vector {
		binary.LittleEndian.PutUint32(blob[4*i:], math.Float32bits(value))
	}
	return blob, nil
}
