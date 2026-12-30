// Package compression переиспользует рабочие буферы gzip у агента и сервера.
package compression

import (
	"compress/gzip"
	"io"
	"sync/atomic"
)

type WriterCache struct {
	idle atomic.Pointer[gzip.Writer]
}

func (c *WriterCache) Acquire(dst io.Writer) *gzip.Writer {
	w := c.idle.Swap(nil)
	if w == nil {
		return gzip.NewWriter(dst)
	}
	w.Reset(dst)
	return w
}

func (c *WriterCache) Release(w *gzip.Writer) error {
	err := w.Close()
	w.Reset(io.Discard)
	c.idle.Store(w)
	return err
}
