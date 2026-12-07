package mpb

import (
	"io"
	"time"
)

type proxyWriter struct {
	w   io.Writer
	bar *Bar
}

func (x proxyWriter) Write(p []byte) (int, error) {
	n, err := x.w.Write(p)
	x.bar.IncrBy(n)
	return n, err
}

type proxyWriteReaderFrom struct {
	w   io.Writer
	bar *Bar
}

func (x proxyWriteReaderFrom) Write(p []byte) (int, error) {
	n, err := x.w.Write(p)
	x.bar.IncrBy(n)
	return n, err
}

func (x proxyWriteReaderFrom) ReadFrom(r io.Reader) (int64, error) {
	return x.w.(io.ReaderFrom).ReadFrom(proxyReader{r, x.bar})
}

// ewmaProxyWriteReaderFrom implements its own io.ReaderFrom which will shadow any
// io.ReaderFrom implementation of the underlying io.Writer. This is necessary to
// correctly track ewma counters.
type ewmaProxyWriteReaderFrom struct {
	w   io.Writer
	bar *Bar
}

// This Write method is fallback in case ewmaProxyWriteReaderFrom is wrapped in
// a wrapper that does not forward its ReadFrom method.
func (x ewmaProxyWriteReaderFrom) Write(p []byte) (int, error) {
	start := time.Now()
	n, err := x.w.Write(p)
	x.bar.EwmaIncrBy(n, time.Since(start))
	return n, err
}

func (x ewmaProxyWriteReaderFrom) ReadFrom(r io.Reader) (int64, error) {
	return copyBuffer(x.w, r, nil, x.bar)
}

func newProxyWriter(b *Bar, w io.Writer) io.Writer {
	if len(b.ewmaDecorators) > 0 {
		return ewmaProxyWriteReaderFrom{w, b}
	}
	if _, ok := w.(io.ReaderFrom); ok {
		return proxyWriteReaderFrom{w, b}
	}
	return proxyWriter{w, b}
}
