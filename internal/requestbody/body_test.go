package requestbody

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestBytes(t *testing.T) {
	const payload = `[{"id":"PollCount","type":"counter","delta":1}]`
	req := httptest.NewRequest(http.MethodPost, "/updates", strings.NewReader(payload))
	first, err := Bytes(req)
	require.NoError(t, err)
	again, err := Bytes(req)
	require.NoError(t, err)
	require.Equal(t, payload, string(again))
	require.Same(t, &first[0], &again[0])

	_, err = io.CopyN(io.Discard, req.Body, 1)
	require.NoError(t, err)
	rest, err := Bytes(req)
	require.NoError(t, err)
	require.Equal(t, payload[1:], string(rest))
	read, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, rest, read)
}

func TestBytesReadError(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/updates", iotest.ErrReader(io.ErrUnexpectedEOF))
	_, err := Bytes(req)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
