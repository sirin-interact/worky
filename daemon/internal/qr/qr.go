// Package qr draws a text as a QR code. It does what a link needs and no more:
// bytes, at the lowest level of error correction, as the code is read from a
// screen, where nothing is torn off it.
package qr

import (
	"errors"
	"strings"
)

// Per version, from 1 on, at level L: the bytes of error correction in a block,
// and the number of blocks.
var (
	correction = [40]int{7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30}
	blockCount = [40]int{1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25}
)

// Code has the modules of a QR code, row by row. True is a dark one. The margin
// of four modules around it is not part of it.
type Code [][]bool

// Rows returns the code as text: 1 for a dark module, and 0 for a light one.
func (c Code) Rows() []string {
	rows := make([]string, len(c))
	for y, row := range c {
		var out strings.Builder
		for _, dark := range row {
			if dark {
				out.WriteByte('1')
			} else {
				out.WriteByte('0')
			}
		}
		rows[y] = out.String()
	}
	return rows
}

// Encode returns the smallest code that holds text.
func Encode(text string) (Code, error) {
	version, capacity := 0, 0
	for v := 1; v <= 40; v++ {
		if capacity = room(v)/8 - correction[v-1]*blockCount[v-1]; 4+lengthBits(v)+8*len(text) <= capacity*8 {
			version = v
			break
		}
	}
	if version == 0 {
		return nil, errors.New("the text is too long for a QR code")
	}
	d := newDrawing(version)
	d.fixed()
	d.data(interleave(version, words(text, version, capacity)))
	return d.dark, nil
}

func lengthBits(version int) int {
	if version < 10 {
		return 8
	}
	return 16
}

// room returns how many modules a version has for data and error correction.
func room(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		a := v/7 + 2
		n -= (25*a-10)*a - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n
}

// words returns the text with what goes before and after it, as bytes.
func words(text string, version, capacity int) []byte {
	var out []byte
	bits, held := 0, 0
	put := func(value, count int) {
		for i := count - 1; i >= 0; i-- {
			held = held<<1 | value>>i&1
			if bits++; bits%8 == 0 {
				out = append(out, byte(held))
				held = 0
			}
		}
	}
	put(0b0100, 4) // bytes
	put(len(text), lengthBits(version))
	for i := range len(text) {
		put(int(text[i]), 8)
	}
	put(0, min(4, capacity*8-bits))
	put(0, (8-bits%8)%8)
	for pad := byte(0xEC); len(out) < capacity; pad ^= 0xEC ^ 0x11 {
		out = append(out, pad)
	}
	return out
}

// interleave splits the data into blocks, adds the error correction of each,
// and mixes them.
func interleave(version int, data []byte) []byte {
	count, extra, total := blockCount[version-1], correction[version-1], room(version)/8
	// The first ones are a byte shorter than the others.
	short, length := count-total%count, total/count-extra
	div := divisor(extra)
	blocks, checks := make([][]byte, count), make([][]byte, count)
	for i := range count {
		n := length
		if i >= short {
			n++
		}
		blocks[i], data = data[:n], data[n:]
		checks[i] = remainder(blocks[i], div)
	}
	out := make([]byte, 0, total)
	for i := range length + 1 {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := range extra {
		for _, c := range checks {
			out = append(out, c[i])
		}
	}
	return out
}

// mul multiplies in the field of 256 elements that the error correction is in.
func mul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ z>>7*0x11D
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func divisor(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for range degree {
		for i := range out {
			out[i] = mul(out[i], root)
			if i+1 < degree {
				out[i] ^= out[i+1]
			}
		}
		root = mul(root, 2)
	}
	return out
}

func remainder(data, div []byte) []byte {
	out := make([]byte, len(div))
	for _, b := range data {
		factor := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i, c := range div {
			out[i] ^= mul(c, factor)
		}
	}
	return out
}

type drawing struct {
	version, size int
	dark, taken   Code // taken are the modules that are not for data
}

func newDrawing(version int) *drawing {
	d := &drawing{version: version, size: version*4 + 17}
	for range d.size {
		d.dark, d.taken = append(d.dark, make([]bool, d.size)), append(d.taken, make([]bool, d.size))
	}
	return d
}

func (d *drawing) put(x, y int, dark bool) { d.dark[y][x], d.taken[y][x] = dark, true }

func far(dx, dy int) int { return max(dx, -dx, dy, -dy) }

// fixed draws what readers find their way by, and what says how the data is
// written.
func (d *drawing) fixed() {
	n, v := d.size, d.version
	for i := range n {
		d.put(6, i, i%2 == 0)
		d.put(i, 6, i%2 == 0)
	}
	for _, at := range [][2]int{{3, 3}, {n - 4, 3}, {3, n - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				if x, y := at[0]+dx, at[1]+dy; x >= 0 && x < n && y >= 0 && y < n {
					d.put(x, y, far(dx, dy) != 2 && far(dx, dy) != 4)
				}
			}
		}
	}
	d.alignment()
	if v >= 7 {
		rest := v
		for range 12 {
			rest = rest<<1 ^ rest>>11*0x1F25
		}
		bits := v<<12 | rest
		for i := range 18 {
			on := bits>>i&1 == 1
			d.put(n-11+i%3, i/3, on)
			d.put(i/3, n-11+i%3, on)
		}
	}
	// Level L, and the first of the masks. Any mask can be read. The others
	// are for data that happens to look like this one, and links do not.
	format := 1 << 3
	rest := format
	for range 10 {
		rest = rest<<1 ^ rest>>9*0x537
	}
	bits := (format<<10 | rest) ^ 0x5412
	on := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		d.put(8, i, on(i))
	}
	d.put(8, 7, on(6))
	d.put(8, 8, on(7))
	d.put(7, 8, on(8))
	for i := 9; i < 15; i++ {
		d.put(14-i, 8, on(i))
	}
	for i := range 8 {
		d.put(n-1-i, 8, on(i))
	}
	for i := 8; i < 15; i++ {
		d.put(8, n-15+i, on(i))
	}
	d.put(8, n-8, true)
}

func (d *drawing) alignment() {
	v := d.version
	if v == 1 {
		return
	}
	count := v/7 + 2
	step := (v*4 + count*2 + 1) / (count*2 - 2) * 2
	if v == 32 {
		step = 26
	}
	places := make([]int, count)
	places[0] = 6
	for i := 1; i < count; i++ {
		places[i] = d.size - 7 - (count-1-i)*step
	}
	for i, x := range places {
		for j, y := range places {
			if i == 0 && j == 0 || i == 0 && j == count-1 || i == count-1 && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					d.put(x+dx, y+dy, far(dx, dy) != 1)
				}
			}
		}
	}
}

// data fills the rest, in pairs of columns from the right, up and down in turn.
func (d *drawing) data(bytes []byte) {
	i := 0
	for right := d.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for down := range d.size {
			for x := right; x > right-2; x-- {
				y := down
				if (right+1)&2 == 0 {
					y = d.size - 1 - down
				}
				if d.taken[y][x] {
					continue
				}
				on := i < len(bytes)*8 && bytes[i>>3]>>(7-i&7)&1 == 1
				i++
				d.dark[y][x] = on != ((x+y)%2 == 0)
			}
		}
	}
}
