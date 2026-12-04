package mpb

import (
	"io"
	"time"
)

type proxyReader struct {
	r   io.Reader
	bar *Bar
}

func (x proxyReader) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	x.bar.IncrBy(n)
	return n, err
}

type proxyReadWriterTo struct {
	r   io.Reader
	bar *Bar
}

func (x proxyReadWriterTo) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	x.bar.IncrBy(n)
	return n, err
}

func (x proxyReadWriterTo) WriteTo(w io.Writer) (int64, error) {
	return x.r.(io.WriterTo).WriteTo(proxyWriter{w, x.bar})
}

// ewmaProxyReadWriterTo implements its own io.WriterTo which will shadow any
// io.WriterTo implementation of the underlying io.Reader. This is necessary to
// correctly track ewma counters.
type ewmaProxyReadWriterTo struct {
	r   io.Reader
	bar *Bar
}

// This Read method is fallback in case ewmaProxyReadWriterTo is wrapped in
// a wrapper that does not forward its WriteTo method.
func (x ewmaProxyReadWriterTo) Read(p []byte) (int, error) {
	start := time.Now()
	n, err := x.r.Read(p)
	x.bar.EwmaIncrBy(n, time.Since(start))
	return n, err
}

func (x ewmaProxyReadWriterTo) WriteTo(w io.Writer) (int64, error) {
	return copyBuffer(w, x.r, nil, x.bar)
}

func newProxyReader(b *Bar, r io.Reader) io.Reader {
	if len(b.ewmaDecorators) > 0 {
		return ewmaProxyReadWriterTo{r, b}
	}
	if _, ok := r.(io.WriterTo); ok {
		return proxyReadWriterTo{r, b}
	}
	return proxyReader{r, b}
}
