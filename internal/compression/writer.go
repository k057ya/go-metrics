// Package compression переиспользует рабочие буферы gzip у агента и сервера.
package compression

import (
	"compress/gzip"
	"io"
	"sync/atomic"
)

// WriterCache позволяет повторно использовать один свободный [gzip.Writer].
// Нулевое значение готово к работе. После первого использования кеш нельзя копировать.
type WriterCache struct {
	idle atomic.Pointer[gzip.Writer]
}

// Acquire возвращает новый или переиспользованный поток сжатия для записи в dst.
// По окончании записи вызовите [WriterCache.Release].
func (c *WriterCache) Acquire(dst io.Writer) *gzip.Writer {
	w := c.idle.Swap(nil)
	if w == nil {
		return gzip.NewWriter(dst)
	}
	w.Reset(dst)
	return w
}

// Release завершает поток gzip, возвращает w в кеш и сообщает об ошибке закрытия.
// После вызова использовать w нельзя.
func (c *WriterCache) Release(w *gzip.Writer) error {
	err := w.Close()
	w.Reset(io.Discard)
	c.idle.Store(w)
	return err
}
