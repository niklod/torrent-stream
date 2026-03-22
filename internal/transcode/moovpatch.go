package transcode

import (
	"bytes"
	"encoding/binary"
	"io"
	"log"
)

// newMoovPatcher wraps dst with a writer that intercepts the initial boxes of a
// fragmented MP4 stream. When it encounters the moov box it patches all duration
// fields (mvhd, tkhd, mdhd) to reflect the actual total duration, then switches
// to direct pass-through for all subsequent data.
//
// If durationSecs is 0 the original dst is returned unchanged.
func newMoovPatcher(dst io.Writer, durationSecs float64) io.Writer {
	if durationSecs <= 0 {
		return dst
	}
	return &moovPatcher{dst: dst, duration: durationSecs}
}

type moovPatcher struct {
	dst      io.Writer
	duration float64
	buf      bytes.Buffer
	done     bool
}

func (m *moovPatcher) Write(p []byte) (int, error) {
	if m.done {
		return m.dst.Write(p)
	}
	m.buf.Write(p)
	if err := m.flush(); err != nil {
		return 0, err
	}
	return len(p), nil
}

// flush processes complete boxes from the head of the buffer.
// Non-moov boxes are forwarded immediately. The moov box is patched before
// forwarding, after which the patcher switches to pass-through mode.
func (m *moovPatcher) flush() error {
	for {
		data := m.buf.Bytes()
		if len(data) < 8 {
			return nil
		}

		size := int(binary.BigEndian.Uint32(data[0:4]))
		if size < 8 {
			return nil // malformed box
		}
		if len(data) < size {
			return nil // incomplete box; wait for more data
		}

		boxType := string(data[4:8])
		box := make([]byte, size)
		copy(box, data[:size])
		m.buf.Next(size)

		if boxType == "moov" {
			log.Printf("moovpatch: patching moov (%d bytes) with duration=%.3fs", size, m.duration)
			patched := cloneAndPatchMoov(box, m.duration)
			if _, err := m.dst.Write(patched); err != nil {
				return err
			}
			m.done = true
			// Emit anything that arrived after the moov in the same batch.
			if remaining := m.buf.Bytes(); len(remaining) > 0 {
				_, err := m.dst.Write(remaining)
				m.buf.Reset()
				return err
			}
			return nil
		}

		if _, err := m.dst.Write(box); err != nil {
			return err
		}
	}
}

func cloneAndPatchMoov(moov []byte, durationSecs float64) []byte {
	out := make([]byte, len(moov))
	copy(out, moov)
	// Skip the 8-byte box header (size + "moov") before recursing.
	patchBoxTree(out, 8, len(out), durationSecs)
	return out
}

// patchBoxTree recursively walks MP4 container boxes and patches duration fields.
func patchBoxTree(data []byte, start, end int, durationSecs float64) {
	pos := start
	for pos+8 <= end {
		size := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		if size < 8 || pos+size > end {
			break
		}
		boxType := string(data[pos+4 : pos+8])
		switch boxType {
		case "trak", "mdia", "minf", "stbl", "edts":
			patchBoxTree(data, pos+8, pos+size, durationSecs)
		case "mvhd", "tkhd", "mdhd":
			patchFullBoxDuration(data, pos, size, durationSecs)
		}
		pos += size
	}
}

// patchFullBoxDuration patches the duration field in mvhd, tkhd, or mdhd.
// Duration is stored as ticks = durationSecs * timescale.
func patchFullBoxDuration(data []byte, offset, size int, durationSecs float64) {
	// After [size(4)][type(4)]: version(1) + flags(3).
	if offset+12 > len(data) {
		return
	}
	version := data[offset+8]

	var timescaleOff, durationOff int
	var is64bit bool

	// Box layout after [size(4)][type(4)]:
	//   [version(1)][flags(3)] = 4 bytes  →  fields start at offset+12
	// version 0: ctime(4) mtime(4) timescale(4) duration(4)
	// version 1: ctime(8) mtime(8) timescale(4) duration(8)
	switch version {
	case 0:
		timescaleOff = offset + 20 // 12 + ctime(4) + mtime(4)
		durationOff = offset + 24  // timescaleOff + timescale(4)
	case 1:
		timescaleOff = offset + 28 // 12 + ctime(8) + mtime(8)
		durationOff = offset + 32  // timescaleOff + timescale(4)
		is64bit = true
	default:
		return
	}

	needed := durationOff + 4
	if is64bit {
		needed = durationOff + 8
	}
	if needed > offset+size || needed > len(data) {
		return
	}

	timescale := binary.BigEndian.Uint32(data[timescaleOff : timescaleOff+4])
	if timescale == 0 {
		return
	}

	ticks := uint64(durationSecs * float64(timescale))
	if is64bit {
		binary.BigEndian.PutUint64(data[durationOff:durationOff+8], ticks)
	} else {
		if ticks > 0xFFFFFFFF {
			ticks = 0xFFFFFFFF
		}
		binary.BigEndian.PutUint32(data[durationOff:durationOff+4], uint32(ticks))
	}
}
