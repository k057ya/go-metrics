package compression

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriterCacheAfterCloseError(t *testing.T) {
	var writers WriterCache
	reader, broken := io.Pipe()
	require.NoError(t, reader.Close())
	defer broken.Close()
	w := writers.Acquire(broken)
	w.Name = "previous"
	require.ErrorIs(t, writers.Release(w), io.ErrClosedPipe)

	var dst bytes.Buffer
	w = writers.Acquire(&dst)
	_, err := io.WriteString(w, "next stream")
	require.NoError(t, err)
	require.NoError(t, writers.Release(w))
	zr, err := gzip.NewReader(&dst)
	require.NoError(t, err)
	require.Empty(t, zr.Name)
	data, err := io.ReadAll(zr)
	require.NoError(t, err)
	require.NoError(t, zr.Close())
	require.Equal(t, "next stream", string(data))
}

func BenchmarkWriterCacheParallel(b *testing.B) {
	var writers WriterCache
	body := []byte(`[{"id":"PollCount","type":"counter","delta":1},{"id":"Alloc","type":"gauge","value":12.5}]`)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			w := writers.Acquire(io.Discard)
			_, err := w.Write(body)
			closeErr := writers.Release(w)
			if err != nil || closeErr != nil {
				b.Errorf("gzip write: %v, close: %v", err, closeErr)
				return
			}
		}
	})
}
