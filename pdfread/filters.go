package pdfread

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

// Decode returns a stream's data with its filters removed. Image encodings
// (DCT, CCITT, JBIG2, JPX) are left in place: they come last in a filter
// chain and only images use them.
func (f *File) Decode(s Stream) ([]byte, error) {
	data := s.Raw
	var filters []Name
	switch v := f.Resolve(s.Dict["Filter"]).(type) {
	case Name:
		filters = []Name{v}
	case Array:
		for _, x := range v {
			if n, ok := f.Resolve(x).(Name); ok {
				filters = append(filters, n)
			}
		}
	}
	var parms []Dict
	switch v := f.Resolve(s.Dict["DecodeParms"]).(type) {
	case Dict:
		parms = []Dict{v}
	case Array:
		for _, x := range v {
			parms = append(parms, f.Dict(x))
		}
	}
	for i, name := range filters {
		var p Dict
		if i < len(parms) {
			p = parms[i]
		}
		var err error
		switch name {
		case "FlateDecode", "Fl":
			data, err = inflate(data)
			if err == nil {
				data, err = f.predict(data, p)
			}
		case "LZWDecode", "LZW":
			early := 1
			if v, ok := f.Num(p["EarlyChange"]); ok {
				early = int(v)
			}
			data, err = lzwDecode(data, early)
			if err == nil {
				data, err = f.predict(data, p)
			}
		case "RunLengthDecode", "RL":
			data, err = runLength(data)
		case "ASCIIHexDecode", "AHx":
			data = asciiHex(data)
		case "ASCII85Decode", "A85":
			data, err = ascii85(data)
		case "DCTDecode", "DCT", "CCITTFaxDecode", "CCF", "JBIG2Decode", "JPXDecode":
			return data, nil
		default:
			return nil, fmt.Errorf("stream filter %s is not supported", name)
		}
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

func inflate(b []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(r, MaxStreamOutput+1))
	if len(out) > MaxStreamOutput {
		return nil, errors.New("stream too large")
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil // a damaged end is tolerated, as viewers do
}

func (f *File) predict(b []byte, p Dict) ([]byte, error) {
	if p == nil {
		return b, nil
	}
	pred, _ := f.Num(p["Predictor"])
	if pred < 10 {
		return b, nil
	}
	colors, cols, bpc := 1.0, 1.0, 8.0
	if v, ok := f.Num(p["Colors"]); ok {
		colors = v
	}
	if v, ok := f.Num(p["Columns"]); ok {
		cols = v
	}
	if v, ok := f.Num(p["BitsPerComponent"]); ok {
		bpc = v
	}
	bpp := int(colors*bpc+7) / 8
	row := int(colors*bpc*cols+7) / 8
	if bpp < 1 || row < 1 || row > 1<<24 {
		return nil, errors.New("bad predictor parameters")
	}
	var out []byte
	prev := make([]byte, row)
	for i := 0; i+row < len(b)+1 && i < len(b); i += row + 1 {
		typ := b[i]
		cur := make([]byte, row)
		copy(cur, b[i+1:min(len(b), i+1+row)])
		for k := 0; k < row; k++ {
			var a, c byte
			if k >= bpp {
				a, c = cur[k-bpp], prev[k-bpp]
			}
			up := prev[k]
			switch typ {
			case 1:
				cur[k] += a
			case 2:
				cur[k] += up
			case 3:
				cur[k] += byte((int(a) + int(up)) / 2)
			case 4:
				cur[k] += paeth(a, up, c)
			}
		}
		out = append(out, cur...)
		prev = cur
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func asciiHex(b []byte) []byte {
	var out []byte
	var hi byte
	half := false
	for _, c := range b {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		case c == '>':
			if half {
				out = append(out, hi<<4)
			}
			return out
		default:
			continue
		}
		if half {
			out = append(out, hi<<4|v)
		} else {
			hi = v
		}
		half = !half
	}
	return out
}

func ascii85(b []byte) ([]byte, error) {
	var out []byte
	var group [5]byte
	n := 0
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '~' {
			break
		}
		if c == 'z' && n == 0 {
			out = append(out, 0, 0, 0, 0)
			continue
		}
		if c < '!' || c > 'u' {
			continue
		}
		group[n] = c - '!'
		n++
		if n == 5 {
			var v uint32
			for _, g := range group {
				v = v*85 + uint32(g)
			}
			out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			n = 0
		}
	}
	if n > 0 {
		for k := n; k < 5; k++ {
			group[k] = 84
		}
		var v uint32
		for _, g := range group {
			v = v*85 + uint32(g)
		}
		full := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, full[:n-1]...)
	}
	return out, nil
}

// lzwDecode reads LZW data as PDF writes it: codes of 9 to 12 bits, most
// significant bit first, 256 clears the table and 257 ends the data. With
// early set (the PDF default) the code width grows one code early.
func lzwDecode(b []byte, early int) ([]byte, error) {
	var out []byte
	table := make([][]byte, 0, 4096)
	reset := func() {
		table = table[:0]
		for i := 0; i < 256; i++ {
			table = append(table, []byte{byte(i)})
		}
		table = append(table, nil, nil) // 256 clear, 257 end
	}
	reset()
	width := 9
	var bits uint32
	nbits := 0
	var prev []byte
	for _, c := range b {
		bits = bits<<8 | uint32(c)
		nbits += 8
		for nbits >= width {
			code := int(bits>>(nbits-width)) & (1<<width - 1)
			nbits -= width
			switch {
			case code == 256:
				reset()
				width, prev = 9, nil
				continue
			case code == 257:
				return out, nil
			}
			var entry []byte
			switch {
			case code < len(table) && table[code] != nil:
				entry = table[code]
			case code == len(table) && prev != nil:
				entry = append(append([]byte{}, prev...), prev[0])
			default:
				return out, errors.New("damaged LZW data")
			}
			out = append(out, entry...)
			if len(out) > MaxStreamOutput {
				return nil, errors.New("stream too large")
			}
			if prev != nil && len(table) < 4096 {
				table = append(table, append(append([]byte{}, prev...), entry[0]))
			}
			prev = entry
			if n := len(table) + early; n >= 1<<width && width < 12 {
				width++
			}
		}
	}
	return out, nil
}

// runLength undoes RunLengthDecode: a length byte n, then n+1 bytes to
// copy (n < 128) or one byte repeated 257-n times (n > 128); 128 ends.
func runLength(b []byte) ([]byte, error) {
	var out []byte
	for i := 0; i < len(b); {
		n := int(b[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			if i+n+1 > len(b) {
				return out, errors.New("damaged run-length data")
			}
			out = append(out, b[i:i+n+1]...)
			i += n + 1
		default:
			if i >= len(b) {
				return out, errors.New("damaged run-length data")
			}
			out = append(out, bytes.Repeat(b[i:i+1], 257-n)...)
			i++
		}
		if len(out) > MaxStreamOutput {
			return nil, errors.New("stream too large")
		}
	}
	return out, nil
}
