// Package compression переиспользует рабочие буферы gzip у агента и сервера.
package compression

import (
	"compress/gzip"
	"io"
	"sync"
)

// WriterCache хранит пул [gzip.Writer] для параллельного сжатия.
// Нулевое значение готово к работе. После первого использования кеш нельзя копировать.
type WriterCache struct {
	idle sync.Pool
}

// Acquire возвращает новый или переиспользованный поток сжатия для записи в dst.
// По окончании записи вызовите [WriterCache.Release].
func (c *WriterCache) Acquire(dst io.Writer) *gzip.Writer {
	if w, ok := c.idle.Get().(*gzip.Writer); ok {
		w.Reset(dst)
		return w
	}
	return gzip.NewWriter(dst)
}

// Release завершает поток gzip, возвращает w в кеш и сообщает об ошибке закрытия.
// После вызова использовать w нельзя.
func (c *WriterCache) Release(w *gzip.Writer) error {
	err := w.Close()
	// Не удерживаем в пуле буфер запроса или HTTP-ответ.
	w.Reset(io.Discard)
	c.idle.Put(w)
	return err
}
