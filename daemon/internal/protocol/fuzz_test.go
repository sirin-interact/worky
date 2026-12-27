package protocol

import (
	"bytes"
	"testing"
)

// A frame comes from the network. It is either refused or means what it says.
func FuzzParseFrame(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{byte(FrameInput), 0, 0, 0, 1, 'h', 'i'})
	f.Add([]byte{byte(FrameReply), 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 9, 'x'})
	f.Add([]byte{byte(FrameResize), 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 9, 0, 80, 0, 24})
	f.Fuzz(func(t *testing.T, data []byte) {
		frame, err := ParseFrame(data)
		if err != nil {
			return
		}
		// What follows a frame of fixed length is ignored.
		if again := AppendFrame(nil, frame); !bytes.HasPrefix(data, again) || (len(again) < len(data) && frame.Payload != nil) {
			t.Errorf("%x was read as %+v, which is written as %x", data, frame, again)
		}
	})
}
