//go:build !linux

package overlaytun

// Open returns ErrUnsupportedPlatform off Linux.
func Open(Config) (PacketIO, error) {
	return nil, ErrUnsupportedPlatform
}
