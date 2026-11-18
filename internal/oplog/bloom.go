package oplog

import (
	"encoding/binary"
	"hash/fnv"
	"strings"
	"unicode"
)

// bloom is a word filter for one closed segment: a search whose words are
// not all in it skips the segment without reading it.
type bloom struct {
	bits []byte
}

const bloomHashes = 4

// newBloom sizes the filter from the segment's raw size: one byte per eight
// bytes of log, between 1 KiB and 1 MiB.
func newBloom(rawBytes int64) *bloom {
	size := min(max(rawBytes/8, 1<<10), 1<<20)
	return &bloom{bits: make([]byte, size)}
}

func (b *bloom) positions(word string) [bloomHashes]uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(word))
	first := h.Sum64()
	second := first>>33 | first<<31 | 1
	total := uint64(len(b.bits)) * 8
	var out [bloomHashes]uint64
	for i := range out {
		out[i] = (first + uint64(i)*second) % total
	}
	return out
}

func (b *bloom) add(word string) {
	for _, position := range b.positions(word) {
		b.bits[position/8] |= 1 << (position % 8)
	}
}

func (b *bloom) has(word string) bool {
	if b == nil || len(b.bits) == 0 {
		return true
	}
	for _, position := range b.positions(word) {
		if b.bits[position/8]&(1<<(position%8)) == 0 {
			return false
		}
	}
	return true
}

func (b *bloom) marshal() []byte {
	out := make([]byte, 4+len(b.bits))
	binary.BigEndian.PutUint32(out, uint32(len(b.bits)))
	copy(out[4:], b.bits)
	return out
}

func unmarshalBloom(raw []byte) *bloom {
	if len(raw) < 4 {
		return nil
	}
	size := int(binary.BigEndian.Uint32(raw))
	if size != len(raw)-4 || size == 0 {
		return nil
	}
	return &bloom{bits: raw[4:]}
}

// grams are the lower-case three-character pieces of every run of letters
// and digits. Search matches substrings, so a filter of whole words could
// wrongly skip a segment; any substring of three or more characters inside
// a run contains some of its grams. Runs shorter than three characters add
// nothing (a search for them reads every segment).
func grams(text string) []string {
	out := []string{}
	for _, field := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		runes := []rune(field)
		for i := 0; i+3 <= len(runes); i++ {
			out = append(out, string(runes[i:i+3]))
		}
	}
	return out
}
