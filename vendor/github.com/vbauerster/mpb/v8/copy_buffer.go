package mpb

import (
	"errors"
	"io"
	"sync"
	"time"
)

var pool4KiB = sync.Pool{
	New: func() any {
		b := make([]byte, 4096)
		return &b
	},
}

var pool8KiB = sync.Pool{
	New: func() any {
		b := make([]byte, 8192)
		return &b
	},
}

var pool16KiB = sync.Pool{
	New: func() any {
		b := make([]byte, 16384)
		return &b
	},
}

var pool32KiB = sync.Pool{
	New: func() any {
		b := make([]byte, 32768)
		return &b
	},
}

// errInvalidWrite means that a write returned an impossible count.
var errInvalidWrite = errors.New("invalid write result")

// copyBuffer is a shameless copy paste of the same function from std lib's io.go with necessary
// changes to track ewma counters.
func copyBuffer(dst io.Writer, src io.Reader, buf []byte, bar *Bar) (written int64, err error) {
	if buf == nil {
		var size int64 = 32768
		if l, ok := src.(*io.LimitedReader); ok && size > l.N {
			size = max(l.N, 1)
		}
		switch size {
		case 32768:
			p := pool32KiB.Get().(*[]byte)
			defer pool32KiB.Put(p)
			buf = *p
		case 16384:
			p := pool16KiB.Get().(*[]byte)
			defer pool16KiB.Put(p)
			buf = *p
		case 8192:
			p := pool8KiB.Get().(*[]byte)
			buf = *p
		case 4096:
			p := pool4KiB.Get().(*[]byte)
			defer pool4KiB.Put(p)
			buf = *p
		default:
			buf = make([]byte, size)
		}
	}
	for {
		start := time.Now()
		nr, er := src.Read(buf)
		if nr > 0 {
			nw, ew := dst.Write(buf[0:nr])
			if nw < 0 || nr < nw {
				nw = 0
				if ew == nil {
					ew = errInvalidWrite
				}
			}
			written += int64(nw)
			if ew != nil {
				err = ew
				break
			}
			if nr != nw {
				err = io.ErrShortWrite
				break
			}
		}
		bar.EwmaIncrBy(nr, time.Since(start))
		if er != nil {
			if er != io.EOF {
				err = er
			}
			break
		}
	}
	return written, err
}
