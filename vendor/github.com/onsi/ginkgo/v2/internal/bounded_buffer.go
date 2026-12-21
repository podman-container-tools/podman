package internal

import (
	"fmt"
	"math"
	"sync"
	"unicode/utf8"

	"github.com/onsi/ginkgo/v2/types"
)

func defaultOutputCaptureLimit() int {
	limit, _ := types.ParseOutputCaptureLimit("")
	return limit
}

// TruncationMarker returns the text that replaces the bytes a BoundedBuffer dropped.  Every holder of captured output renders with it.
func TruncationMarker(dropped int) string {
	return fmt.Sprintf("\n…[%d bytes truncated, see --output-capture-limit]…\n", dropped)
}

/*
BoundedBuffer holds at most limit bytes of what is written to it: the first half and the last half.  It keeps count of every byte written,
so Len reports the length of the whole stream and MapOffset translates a position in that stream into a position in String.

A limit of 0 means unlimited.  BoundedBuffer is safe for concurrent use.
*/
type BoundedBuffer struct {
	lock sync.Mutex

	headLimit int
	tailLimit int

	head       []byte
	headClosed bool
	tail       []byte
	tailStart  int // once tail is full it is a ring and tailStart indexes its oldest byte
	total      int
}

func NewBoundedBuffer(limit int) *BoundedBuffer {
	if limit <= 0 {
		return &BoundedBuffer{headLimit: math.MaxInt / 4, tailLimit: math.MaxInt / 4}
	}
	return &BoundedBuffer{headLimit: limit / 2, tailLimit: limit - limit/2}
}

func (b *BoundedBuffer) Write(p []byte) (int, error) {
	if b == nil {
		return len(p), nil
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.write(p)
	return len(p), nil
}

func (b *BoundedBuffer) WriteString(s string) (int, error) {
	return b.Write([]byte(s))
}

func (b *BoundedBuffer) write(p []byte) {
	b.total += len(p)
	if !b.headClosed {
		n := min(b.headLimit-len(b.head), len(p))
		b.head = appendWithin(b.head, p[:n], b.headLimit)
		p = p[n:]
		if len(p) == 0 {
			return
		}
		b.headClosed = true
	}

	if len(p) >= b.tailLimit {
		b.tail = appendWithin(b.tail[:0], p[len(p)-b.tailLimit:], b.tailLimit)
		b.tailStart = 0
		return
	}
	if len(b.tail) < b.tailLimit {
		n := min(b.tailLimit-len(b.tail), len(p))
		b.tail = appendWithin(b.tail, p[:n], b.tailLimit)
		p = p[n:]
	}
	for len(p) > 0 {
		n := copy(b.tail[b.tailStart:], p)
		p = p[n:]
		b.tailStart = (b.tailStart + n) % b.tailLimit
	}
}

// appendWithin appends src to dst, growing dst to no more than limit bytes of capacity
func appendWithin(dst, src []byte, limit int) []byte {
	if len(dst)+len(src) > cap(dst) {
		grown := make([]byte, len(dst), min(max(2*cap(dst), len(dst)+len(src)), limit))
		copy(grown, dst)
		dst = grown
	}
	return append(dst, src...)
}

// skip accounts for n bytes that were written, and dropped, elsewhere
func (b *BoundedBuffer) skip(n int) {
	if n == 0 {
		return
	}
	b.total += n
	b.headClosed = true
	// what the tail holds now came before the skipped bytes, so it can no longer be shown next to what comes after them
	b.tail = b.tail[:0]
	b.tailStart = 0
}

func (b *BoundedBuffer) orderedTail() []byte {
	if b.tailStart == 0 {
		return b.tail
	}
	out := make([]byte, 0, len(b.tail))
	out = append(out, b.tail[b.tailStart:]...)
	return append(out, b.tail[:b.tailStart]...)
}

// Append writes everything other holds into b, skipping the bytes other dropped, so that b ends up as if it had been written the whole of other's stream.
func (b *BoundedBuffer) Append(other *BoundedBuffer) {
	if b == nil || other == nil {
		return
	}
	other.lock.Lock()
	head := append([]byte{}, other.head...)
	tail := append([]byte{}, other.orderedTail()...)
	dropped := other.total - len(other.head) - len(other.tail)
	other.lock.Unlock()

	b.lock.Lock()
	defer b.lock.Unlock()
	b.write(head)
	b.skip(dropped)
	b.write(tail)
}

// Len is the number of bytes written since the last Reset, including those that were dropped
func (b *BoundedBuffer) Len() int {
	if b == nil {
		return 0
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.total
}

func (b *BoundedBuffer) Truncated() bool {
	if b == nil {
		return false
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.dropped() > 0
}

func (b *BoundedBuffer) dropped() int {
	return b.total - len(b.head) - len(b.tail)
}

func (b *BoundedBuffer) Reset() {
	if b == nil {
		return
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	b.head, b.headClosed, b.tail, b.tailStart, b.total = nil, false, nil, 0, 0
}

// layout says how much of the head and tail String shows: when bytes were dropped, a character split by the cut is dropped too, so the output stays valid UTF-8
func (b *BoundedBuffer) layout() (headLen int, tailSkip int, dropped int) {
	headLen = len(b.head)
	if b.dropped() == 0 {
		return headLen, 0, 0
	}
	for i := 1; i < utf8.UTFMax && i <= len(b.head); i++ {
		if utf8.RuneStart(b.head[len(b.head)-i]) {
			if !utf8.FullRune(b.head[len(b.head)-i:]) {
				headLen -= i
			}
			break
		}
	}
	for tailSkip < utf8.UTFMax-1 && tailSkip < len(b.tail) && !utf8.RuneStart(b.tail[(b.tailStart+tailSkip)%len(b.tail)]) {
		tailSkip++
	}
	return headLen, tailSkip, b.total - headLen - (len(b.tail) - tailSkip)
}

// Bytes returns a copy of what the buffer holds: the head, then the truncation marker and the tail if any bytes were dropped
func (b *BoundedBuffer) Bytes() []byte {
	if b == nil {
		return []byte{}
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	headLen, tailSkip, dropped := b.layout()
	marker := ""
	if dropped > 0 {
		marker = TruncationMarker(dropped)
	}
	out := make([]byte, 0, headLen+len(marker)+len(b.tail)-tailSkip)
	out = append(out, b.head[:headLen]...)
	out = append(out, marker...)
	return append(out, b.orderedTail()[tailSkip:]...)
}

func (b *BoundedBuffer) String() string {
	return string(b.Bytes())
}

// MapOffset translates an offset into the stream written to the buffer into an offset into String.
// An offset into the dropped bytes maps to the start of the truncation marker.
func (b *BoundedBuffer) MapOffset(offset int) int {
	if b == nil {
		return offset
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	headLen, tailSkip, dropped := b.layout()
	if dropped == 0 || offset <= headLen {
		return offset
	}
	if offset < headLen+dropped {
		return headLen
	}
	return min(offset-dropped, headLen+len(b.tail)-tailSkip) + len(TruncationMarker(dropped))
}

func (b *BoundedBuffer) Clone() *BoundedBuffer {
	if b == nil {
		return nil
	}
	b.lock.Lock()
	defer b.lock.Unlock()
	return &BoundedBuffer{
		headLimit:  b.headLimit,
		tailLimit:  b.tailLimit,
		head:       append([]byte{}, b.head...),
		headClosed: b.headClosed,
		tail:       append([]byte{}, b.orderedTail()...),
		total:      b.total,
	}
}
