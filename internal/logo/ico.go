package logo

import (
	"bytes"
	"encoding/binary"
	"image/png"
)

// ICO is the icon as a Windows .ico file, a PNG for each of Sizes.
func ICO() ([]byte, error) {
	var pngs [][]byte
	for _, n := range Sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, Draw(n)); err != nil {
			return nil, err
		}
		pngs = append(pngs, b.Bytes())
	}
	var out bytes.Buffer
	le := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	le([3]uint16{0, 1, uint16(len(pngs))})
	offset := 6 + 16*len(pngs)
	for i, n := range Sizes {
		side := uint8(n) // 256 is written as 0
		le([4]uint8{side, side, 0, 0})
		le([2]uint16{1, 32})
		le([2]uint32{uint32(len(pngs[i])), uint32(offset)})
		offset += len(pngs[i])
	}
	for _, p := range pngs {
		out.Write(p)
	}
	return out.Bytes(), nil
}
